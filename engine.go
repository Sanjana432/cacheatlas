package main

import (
	"container/list"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxTraceBytes = 65536
	maxAccesses   = 2048
)

type Config struct {
	Sets      int    `json:"sets"`
	Ways      int    `json:"ways"`
	LineBytes uint64 `json:"lineBytes"`
}

func (c Config) validate() error {
	if c.Sets < 1 || c.Sets > 128 || c.Sets&(c.Sets-1) != 0 {
		return errors.New("sets must be a power of two from 1 to 128")
	}
	if c.Ways < 1 || c.Ways > 16 {
		return errors.New("ways must be from 1 to 16")
	}
	if c.LineBytes < 4 || c.LineBytes > 256 || c.LineBytes&(c.LineBytes-1) != 0 {
		return errors.New("line size must be a power of two from 4 to 256 bytes")
	}
	return nil
}

type Outcome string

const (
	hit        Outcome = "hit"
	compulsory Outcome = "compulsory"
	capacity   Outcome = "capacity"
	conflict   Outcome = "conflict"
)

type Access struct {
	Address      string  `json:"address"`
	Block        string  `json:"block"`
	Set          int     `json:"set"`
	Tag          string  `json:"tag"`
	Outcome      Outcome `json:"outcome"`
	ShadowHit    bool    `json:"shadowHit"`
	EvictedBlock *string `json:"evictedBlock"`
}

type Report struct {
	Config     Config          `json:"config"`
	Counts     map[Outcome]int `json:"counts"`
	ShadowHits int             `json:"shadowHits"`
	Accesses   []Access        `json:"accesses"`
}

type recency struct {
	limit int
	order list.List
	items map[uint64]*list.Element
}

func newRecency(limit int) *recency {
	return &recency{limit: limit, items: make(map[uint64]*list.Element)}
}

func (r *recency) touch(block uint64) (bool, *uint64) {
	if item, ok := r.items[block]; ok {
		r.order.MoveToFront(item)
		return true, nil
	}
	var evicted *uint64
	if len(r.items) == r.limit {
		oldest := r.order.Back()
		dropped := oldest.Value.(uint64)
		delete(r.items, dropped)
		r.order.Remove(oldest)
		evicted = &dropped
	}
	r.items[block] = r.order.PushFront(block)
	return false, evicted
}

func parseTrace(source string) ([]uint64, error) {
	if len(source) > maxTraceBytes {
		return nil, errors.New("trace exceeds 64 KiB")
	}
	if !utf8.ValidString(source) {
		return nil, errors.New("save the trace as UTF-8 text")
	}
	source = strings.TrimPrefix(source, "\ufeff")
	var addresses []uint64
	for index, raw := range strings.Split(source, "\n") {
		beforeComment, _, _ := strings.Cut(raw, "#")
		token := strings.TrimSpace(beforeComment)
		if token == "" {
			continue
		}
		base := 10
		if strings.HasPrefix(token, "0x") || strings.HasPrefix(token, "0X") {
			token = token[2:]
			base = 16
		}
		address, err := strconv.ParseUint(token, base, 64)
		if err != nil {
			return nil, fmt.Errorf("line %d: expected a decimal or 0x-prefixed 64-bit address", index+1)
		}
		if len(addresses) == maxAccesses {
			return nil, fmt.Errorf("trace allows at most %d accesses", maxAccesses)
		}
		addresses = append(addresses, address)
	}
	if len(addresses) == 0 {
		return nil, errors.New("add at least one address")
	}
	return addresses, nil
}

func simulate(config Config, source string) (Report, error) {
	if err := config.validate(); err != nil {
		return Report{}, err
	}
	addresses, err := parseTrace(source)
	if err != nil {
		return Report{}, err
	}
	return replayAddresses(config, addresses), nil
}

func replayAddresses(config Config, addresses []uint64) Report {
	sets := make([]*recency, config.Sets)
	for index := range sets {
		sets[index] = newRecency(config.Ways)
	}
	shadow := newRecency(config.Sets * config.Ways)
	seen := make(map[uint64]bool)
	report := Report{
		Config:   config,
		Counts:   map[Outcome]int{hit: 0, compulsory: 0, capacity: 0, conflict: 0},
		Accesses: make([]Access, 0, len(addresses)),
	}
	for _, address := range addresses {
		block := address / config.LineBytes
		set := int(block % uint64(config.Sets))
		actualHit, evicted := sets[set].touch(block)
		shadowHit, _ := shadow.touch(block)
		if shadowHit {
			report.ShadowHits++
		}
		outcome := compulsory
		switch {
		case actualHit:
			outcome = hit
		case !seen[block]:
			outcome = compulsory
		case shadowHit:
			outcome = conflict
		default:
			outcome = capacity
		}
		entry := Access{
			Address: hex(address), Block: hex(block), Set: set,
			Tag: hex(block / uint64(config.Sets)), Outcome: outcome, ShadowHit: shadowHit,
		}
		if evicted != nil {
			id := hex(*evicted)
			entry.EvictedBlock = &id
		}
		seen[block] = true
		report.Counts[outcome]++
		report.Accesses = append(report.Accesses, entry)
	}
	return report
}

type sweepRow struct {
	Config     Config          `json:"config"`
	Counts     map[Outcome]int `json:"counts"`
	ShadowHits int             `json:"shadowHits"`
}

type sweepReport struct {
	CapacityBytes uint64     `json:"capacityBytes"`
	AccessCount   int        `json:"accessCount"`
	Rows          []sweepRow `json:"rows"`
}

func sweepAssociativity(lines int, lineBytes uint64, source string) (sweepReport, error) {
	if lines < 1 || lines > 2048 || lines&(lines-1) != 0 {
		return sweepReport{}, errors.New("lines must be a power of two from 1 to 2048")
	}
	if err := (Config{Sets: 1, Ways: 1, LineBytes: lineBytes}).validate(); err != nil {
		return sweepReport{}, err
	}
	addresses, err := parseTrace(source)
	if err != nil {
		return sweepReport{}, err
	}
	result := sweepReport{CapacityBytes: uint64(lines) * lineBytes, AccessCount: len(addresses)}
	for ways := 1; ways <= 16 && ways <= lines; ways *= 2 {
		sets := lines / ways
		if sets > 128 {
			continue
		}
		report := replayAddresses(Config{Sets: sets, Ways: ways, LineBytes: lineBytes}, addresses)
		result.Rows = append(result.Rows, sweepRow{Config: report.Config, Counts: report.Counts, ShadowHits: report.ShadowHits})
	}
	return result, nil
}

func hex(value uint64) string {
	return "0x" + strconv.FormatUint(value, 16)
}
