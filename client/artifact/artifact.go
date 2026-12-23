package artifact

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	mrand "math/rand"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"

	"github.com/ethereum/state-actor/generator"
	"github.com/ethereum/state-actor/genesis"
	"github.com/ethereum/state-actor/internal/autofill"
	"github.com/ethereum/state-actor/internal/entitygen"
	ga "github.com/ethereum/state-actor/internal/genesisartifact"
	"github.com/ethereum/state-actor/internal/genesisheader"
	"github.com/ethereum/state-actor/internal/progress"
	"github.com/ethereum/state-actor/internal/streamsort"
	"github.com/ethereum/state-actor/internal/syscontracts"
)

const (
	framing     = 32
	cancelEvery = 1024
)

type Options struct {
	Version string
	Args    []string
}

type producer struct {
	ctx             context.Context
	cfg             generator.Config
	stats           *generator.Stats
	accounts, codes *streamsort.Store
	stored          map[common.Hash]bool
	streamed        map[common.Address]uint64
	giants          []*autofill.Giant
	sequence        uint64

	storage      *trie.StackTrie
	meter        *progress.SlotWorker
	slots        uint64
	storageBytes uint64
}

func Populate(ctx context.Context, cfg generator.Config, opts Options) (*generator.Stats, error) {
	start := time.Now()
	g := genesis.OrDefault(cfg.Genesis)
	m, err := preflight(&cfg, g, opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.DBPath, 0o755); err != nil {
		return nil, err
	}
	p := &producer{
		ctx:      ctx,
		cfg:      cfg,
		stats:    &generator.Stats{},
		stored:   map[common.Hash]bool{},
		streamed: map[common.Address]uint64{},
		storage:  trie.NewStackTrie(nil),
		meter:    cfg.Progress.SlotMeter().Worker(),
	}
	if p.accounts, err = streamsort.New(cfg.DBPath); err != nil {
		return nil, err
	}
	defer p.accounts.Close()
	if p.codes, err = streamsort.New(cfg.DBPath); err != nil {
		return nil, err
	}
	defer p.codes.Close()

	cfg.Progress.Stage("artifact: phase 1/2 — generating accounts")
	if err := p.collect(); err != nil {
		return nil, err
	}
	p.stats.GenerationTime = time.Since(start)

	written := time.Now()
	cfg.Progress.Stage("artifact: phase 2/2 — writing state")
	names := ga.DataNames()
	if m.Code, err = p.writeCodes(names[0]); err != nil {
		return nil, err
	}
	if m.Parts, p.stats.StateRoot, err = p.writeParts(names[1:]); err != nil {
		return nil, err
	}
	if m.Header, err = ga.HeaderFrom(genesisheader.Build(g, 0, common.Hash{}, p.stats.StateRoot)); err != nil {
		return nil, err
	}
	hash := m.Header.BlockHash(p.stats.StateRoot)
	m.Header.Hash = &hash
	if err := p.writeManifest(m); err != nil {
		return nil, err
	}

	var records uint64
	for _, sum := range m.Parts {
		records += sum.Bytes - framing
	}
	p.stats.StorageSlotsCreated = int(p.slots)
	p.stats.StorageBytes = p.storageBytes
	p.stats.AccountBytes = records - p.storageBytes
	p.stats.CodeBytes = m.Code.Bytes - framing
	p.stats.TotalBytes = p.stats.AccountBytes + p.stats.StorageBytes + p.stats.CodeBytes
	p.stats.DBWriteTime = time.Since(written)
	return p.stats, nil
}

func preflight(cfg *generator.Config, g *genesis.Genesis, opts Options) (*ga.Manifest, error) {
	if cfg.TrieMode != "" && cfg.TrieMode != generator.TrieModeMPT {
		return nil, fmt.Errorf("trie mode %q: the artifact holds an MPT state only", cfg.TrieMode)
	}
	seen := map[common.Address]bool{}
	for i, pe := range cfg.PreAlloc {
		if seen[pe.Address] {
			return nil, fmt.Errorf("PreAlloc[%d]: address %s repeats", i, pe.Address)
		}
		seen[pe.Address] = true
	}
	cfg.GenesisAccounts = maps.Clone(cfg.GenesisAccounts)
	cfg.GenesisCode = maps.Clone(cfg.GenesisCode)
	cfg.GenesisLazyCode = maps.Clone(cfg.GenesisLazyCode)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	for i, pe := range cfg.PreAlloc {
		if !bytes.Equal(cfg.GenesisCode[pe.Address], pe.Code) || cfg.GenesisLazyCode[pe.Address] != pe.LazyCode {
			return nil, fmt.Errorf("account %s: the config does not hold the code of PreAlloc[%d] for the address", pe.Address, i)
		}
	}
	for _, addr := range addresses(cfg.GenesisAccounts) {
		if cfg.GenesisAccounts[addr] == nil {
			return nil, fmt.Errorf("account %s: GenesisAccounts holds nil", addr)
		}
	}
	for _, pe := range cfg.PreAlloc {
		if pe.Storage != nil && len(cfg.GenesisStorage[pe.Address]) > 0 {
			return nil, fmt.Errorf("account %s: storage in both GenesisStorage and PreAlloc", pe.Address)
		}
	}
	if cfg.DBPath == "" {
		return nil, errors.New("no artifact directory")
	}
	for _, name := range append(ga.DataNames(), ga.ManifestName) {
		path := filepath.Join(cfg.DBPath, name)
		switch _, err := os.Lstat(path); {
		case err == nil:
			return nil, fmt.Errorf("%s: %w", path, fs.ErrExist)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}

	config, err := ga.ConfigFromChain(g.Config, syscontracts.DepositContractAddress)
	if err != nil {
		return nil, err
	}
	header, err := ga.HeaderFrom(genesisheader.Build(g, 0, common.Hash{}, common.Hash{}))
	if err != nil {
		return nil, err
	}
	m := &ga.Manifest{
		Config: config,
		Header: header,
		Code:   ga.FileSum{Bytes: framing},
		Generator: map[string]any{
			"name":    "state-actor",
			"version": opts.Version,
			"seed":    cfg.Seed,
			"args":    append([]string{}, opts.Args...),
		},
	}
	for i := range m.Parts {
		m.Parts[i] = ga.FileSum{Bytes: framing}
	}
	if _, err := m.Encode(); err != nil {
		return nil, err
	}
	return m, nil
}

func addresses(accounts map[common.Address]*types.StateAccount) []common.Address {
	return slices.SortedFunc(maps.Keys(accounts), common.Address.Cmp)
}

func (p *producer) collect() error {
	for i, pe := range p.cfg.PreAlloc {
		if pe.Storage != nil {
			p.streamed[pe.Address] = uint64(i)
		}
	}
	for _, addr := range addresses(p.cfg.GenesisAccounts) {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if err := p.addGenesis(addr); err != nil {
			return err
		}
	}
	plan := p.cfg.AutoFill
	if plan == nil {
		return nil
	}

	rng := mrand.New(mrand.NewSource(p.cfg.Seed))
	draw := func(next func(*mrand.Rand) *entitygen.Account) (record, []byte) {
		for {
			a := next(rng)
			if _, taken := p.cfg.GenesisAccounts[a.Address]; taken {
				continue
			}
			r := record{address: a.Address, nonce: a.StateAccount.Nonce, balance: *a.StateAccount.Balance}
			for _, s := range a.Storage {
				r.slots = append(r.slots, slot{key: s.Key, value: s.Value})
			}
			return r, a.Code
		}
	}
	for i := range plan.NumEOAs {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		r, code := draw(plan.DrawEOA)
		if err := p.add(r, code); err != nil {
			return err
		}
		p.stats.AccountsCreated++
		if len(p.stats.SampleEOAs) < 3 {
			p.stats.SampleEOAs = append(p.stats.SampleEOAs, r.address)
		}
		p.cfg.Progress.Tick(int64(i+1), int64(plan.NumEOAs), "EOAs")
	}
	for i := range plan.NumContracts {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		r, code := draw(plan.DrawContract)
		if err := p.add(r, code); err != nil {
			return err
		}
		p.stats.ContractsCreated++
		if len(p.stats.SampleContracts) < 3 {
			p.stats.SampleContracts = append(p.stats.SampleContracts, r.address)
		}
		p.cfg.Progress.Tick(int64(i+1), int64(plan.NumContracts), "contracts")
	}
	for k := range plan.Giants {
		g := plan.Giant(p.cfg.Seed, k)
		p.giants = append(p.giants, g)
		r := record{address: g.Address, nonce: g.Nonce, balance: *g.Balance, source: fromGiant, index: uint64(k)}
		if err := p.add(r, g.Code); err != nil {
			return err
		}
		p.stats.ContractsCreated++
	}
	return nil
}

func (p *producer) addGenesis(addr common.Address) error {
	account := p.cfg.GenesisAccounts[addr]
	r := record{address: addr, nonce: account.Nonce}
	if account.Balance != nil {
		r.balance = *account.Balance
	}
	code := p.cfg.CodeAt(addr)
	if len(account.CodeHash) != 0 && !bytes.Equal(account.CodeHash, crypto.Keccak256(code)) {
		return fmt.Errorf("account %s: CodeHash %#x is not the keccak256 of its code", addr, account.CodeHash)
	}
	if account.Root != types.EmptyRootHash {
		r.root = account.Root
	}
	index, streamed := p.streamed[addr]
	if streamed {
		r.source, r.index = fromPreAlloc, index
	}
	for key, value := range p.cfg.GenesisStorage[addr] {
		r.slots = append(r.slots, slot{key: key, value: value})
	}
	if len(code) == 0 && len(r.slots) == 0 {
		p.stats.AccountsCreated++
	} else {
		p.stats.ContractsCreated++
	}
	return p.add(r, code)
}

func (p *producer) add(r record, code []byte) error {
	ref, err := ga.RefCode(code)
	if err != nil {
		return fmt.Errorf("account %s: %w", r.address, err)
	}
	r.code = ref
	if r.nonce == 0 && r.balance.IsZero() && ref.Kind == ga.KindNone {
		return fmt.Errorf("account %s: empty account", r.address)
	}
	if r.slots, err = sortSlots(r.slots); err != nil {
		return fmt.Errorf("account %s: %w", r.address, err)
	}
	if ref.Kind == ga.KindHash && !p.stored[ref.Hash] {
		if err := p.codes.Put(ref.Hash[:], code); err != nil {
			return err
		}
		p.stored[ref.Hash] = true
	}
	key := binary.BigEndian.AppendUint64(crypto.Keccak256(r.address[:]), p.sequence)
	p.sequence++
	return p.accounts.Put(key, r.encode())
}

type output struct {
	*bufio.Writer
	file *os.File
}

func (p *producer) create(name string) (output, error) {
	f, err := os.OpenFile(filepath.Join(p.cfg.DBPath, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	return output{bufio.NewWriterSize(f, 1<<20), f}, err
}

func (o output) close() error {
	return errors.Join(o.Flush(), o.file.Close())
}

func (p *producer) writeCodes(name string) (ga.FileSum, error) {
	out, err := p.create(name)
	if err != nil {
		return ga.FileSum{}, err
	}
	defer out.file.Close()
	w, err := ga.NewCodeWriter(out)
	if err != nil {
		return ga.FileSum{}, err
	}
	if err := p.codes.Iterate(func(hash, code []byte) error {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		return w.Code(common.BytesToHash(hash), code)
	}); err != nil {
		return ga.FileSum{}, err
	}
	sum, err := w.Close()
	if err != nil {
		return ga.FileSum{}, err
	}
	return sum, out.close()
}

func (p *producer) writeParts(names []string) (sums [16]ga.FileSum, root common.Hash, err error) {
	var (
		out     output
		part    *ga.PartWriter
		current = -1
		state   = trie.NewStackTrie(nil)
		last    common.Hash
		done    int
	)
	defer func() {
		if out.file != nil {
			out.file.Close()
		}
	}()
	finish := func() error {
		if part == nil {
			return nil
		}
		sum, err := part.Close()
		if err != nil {
			return err
		}
		sums[current] = sum
		return out.close()
	}
	advance := func(to int) error {
		for current < to {
			if err := finish(); err != nil {
				return err
			}
			current++
			if out, err = p.create(names[current]); err != nil {
				return err
			}
			if part, err = ga.NewPartWriter(out, byte(current)); err != nil {
				return err
			}
		}
		return nil
	}

	total := int64(p.stats.AccountsCreated + p.stats.ContractsCreated)
	err = p.accounts.Iterate(func(key, value []byte) error {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		addrHash := common.BytesToHash(key[:common.HashLength])
		r := decodeRecord(value)
		if done > 0 && addrHash == last {
			return fmt.Errorf("account %s appears twice", r.address)
		}
		last = addrHash
		if err := advance(int(addrHash[0] >> 4)); err != nil {
			return err
		}
		leaf, err := p.writeAccount(part, addrHash, &r)
		if err != nil {
			return err
		}
		done++
		p.cfg.Progress.Tick(int64(done), total, "accounts")
		return state.Update(addrHash[:], leaf)
	})
	if err != nil {
		return sums, root, err
	}
	if err := advance(len(names) - 1); err != nil {
		return sums, root, err
	}
	if err := finish(); err != nil {
		return sums, root, err
	}
	return sums, state.Hash(), nil
}

func (p *producer) writeAccount(part *ga.PartWriter, addrHash common.Hash, r *record) ([]byte, error) {
	count := uint64(len(r.slots))
	var drained storage
	switch r.source {
	case fromPreAlloc:
		var err error
		if drained, err = p.drain(p.cfg.PreAlloc[r.index].Storage); err != nil {
			return nil, err
		}
		defer drained.store.Close()
		count = drained.nonZero
	case fromGiant:
		count = p.giants[r.index].Slots
	}
	if err := part.Account(addrHash, ga.Account{Address: r.address, Nonce: r.nonce, Balance: &r.balance, Code: r.code, SlotCount: count}); err != nil {
		return nil, err
	}

	p.storage.Reset()
	emit := func(hash, key, value common.Hash) error {
		if p.slots%cancelEvery == 0 {
			if err := p.ctx.Err(); err != nil {
				return err
			}
		}
		p.slots++
		p.meter.Slot()
		if err := part.Slot(hash, key, value); err != nil {
			return err
		}
		trimmed := common.TrimLeftZeroes(value[:])
		p.storageBytes += uint64(common.HashLength + 1 + len(trimmed))
		leaf, err := rlp.EncodeToBytes(trimmed)
		if err != nil {
			return err
		}
		return p.storage.Update(hash[:], leaf)
	}
	switch r.source {
	case inline:
		for _, s := range r.slots {
			if err := emit(s.hash, s.key, s.value); err != nil {
				return nil, err
			}
		}
	case fromPreAlloc:
		if err := drained.replay(emit); err != nil {
			return nil, fmt.Errorf("account %s: %w", r.address, err)
		}
	case fromGiant:
		var err error
		p.giants[r.index].Sorted(func(hash, key, value common.Hash) bool {
			err = emit(hash, key, value)
			return err == nil
		})
		if err != nil {
			return nil, err
		}
	}

	root := p.storage.Hash()
	if r.root != (common.Hash{}) && r.root != root {
		return nil, fmt.Errorf("account %s: StorageRoot %s, the storage gives %s", r.address, r.root, root)
	}
	codeHash := types.EmptyCodeHash[:]
	switch r.code.Kind {
	case ga.KindHash:
		codeHash = r.code.Hash[:]
	case ga.KindDelegation:
		codeHash = crypto.Keccak256(types.AddressToDelegation(r.code.Target))
	}
	return rlp.EncodeToBytes(&types.StateAccount{Nonce: r.nonce, Balance: &r.balance, Root: root, CodeHash: codeHash})
}

type storage struct {
	store        *streamsort.Store
	put, nonZero uint64
}

func (p *producer) drain(slots iter.Seq2[common.Hash, common.Hash]) (storage, error) {
	store, err := streamsort.New(p.cfg.DBPath)
	if err != nil {
		return storage{}, err
	}
	s := storage{store: store}
	slots(func(key, value common.Hash) bool {
		if s.put%cancelEvery == 0 {
			if err = p.ctx.Err(); err != nil {
				return false
			}
		}
		s.put++
		if value != (common.Hash{}) {
			s.nonZero++
		}
		err = store.Put(crypto.Keccak256(key[:]), append(key[:], value[:]...))
		return err == nil
	})
	if err != nil {
		store.Close()
		return storage{}, err
	}
	return s, nil
}

func (s storage) replay(emit func(hash, key, value common.Hash) error) error {
	var read uint64
	if err := s.store.Iterate(func(hash, entry []byte) error {
		read++
		value := common.BytesToHash(entry[common.HashLength:])
		if value == (common.Hash{}) {
			return nil
		}
		return emit(common.BytesToHash(hash), common.BytesToHash(entry[:common.HashLength]), value)
	}); err != nil {
		return err
	}
	if read < s.put {
		return fmt.Errorf("%d of %d storage entries repeat a key", s.put-read, s.put)
	}
	return nil
}

func (p *producer) writeManifest(m *ga.Manifest) error {
	raw, err := m.Encode()
	if err != nil {
		return err
	}
	out, err := p.create(ga.ManifestName)
	if err != nil {
		return err
	}
	defer out.file.Close()
	if _, err := out.Write(raw); err != nil {
		return err
	}
	return out.close()
}
