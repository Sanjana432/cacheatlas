# CacheAtlas

CacheAtlas helps engineers understand why repeated memory reads miss a cache. It replays an address trace through a set-associative LRU cache and a same-capacity, fully associative LRU shadow. It reports what happened to each access and which cache geometry changes the outcome.

## Run locally

Install Go 1.23 or newer, then start the lab.

```sh
go run . serve
```

Open [the local lab](http://127.0.0.1:8197/). Use `go run . serve -port 8297` to choose another port. The HTTP server listens on loopback, and the binary embeds the browser interface. Neither interface needs packages beyond the Go standard library.

## Interview walkthrough

1. Replay **Set collision** with 4 sets, 1 way, and 16 bytes per line. The target gets 12 hits, 2 compulsory misses, and 10 conflict misses. The shadow gets 22 hits. Inspect access 5 to see set 0 evict block `0x14` while the shadow still holds the requested block.
2. Keep 16 bytes per line and switch to 2 sets and 2 ways. Total capacity stays at 64 bytes. Replay to see all 10 conflict misses turn into hits. The shadow hit rate remains unchanged.
3. Load **Sequential stride** to see four target misses where both caches miss a previously seen block. Under the default geometry, the target also hits on two accesses where the shadow misses. Global LRU and per-set LRU admit different replacement histories.

Paste a trace or import UTF-8 text. A trace has one unsigned decimal or hexadecimal byte address per line and can contain blank lines and comments starting with `#`. A UTF-8 byte order mark is accepted.

```text
0x100
0x104 # Same 16-byte line as 0x100
0x140
0x100
```

Save it as `trace.txt` for the command-line version. Both entry points use the same simulator.

```sh
go run . analyze -trace trace.txt -sets 4 -ways 1 -line 16
go run . sweep -trace trace.txt -lines 4 -line 16
go run . sample -name stride
```

Use `-trace -` to read from standard input.

## Model

An address maps to a cache block by integer division by line size. The block maps to a set using the block number modulo the number of sets. Each set and the shadow track LRU order with a linked list and a lookup map. Target and shadow both process each access. The shadow holds as many lines as all the sets combined, and it can place a block in any free slot.

| Target result | Classification |
| --- | --- |
| Hit | Hit |
| Miss on a first reference to this block | Compulsory |
| Miss on a repeated reference with a shadow hit | Conflict |
| Miss on a repeated reference with a shadow miss | Capacity |

The model treats each submitted trace as one initially empty cache run and does not estimate time or model processors, prefetching, writebacks, or multiple cache levels. Classification describes the configured LRU model. CacheAtlas accepts up to 2,048 addresses or 64 KiB of UTF-8 text, 1–128 power-of-two sets, 1–16 ways, and power-of-two lines of 4–256 bytes. Invalid configuration, malformed addresses, and oversized requests produce specific errors. The address, block, tag, and eviction fields remain hexadecimal strings in JSON so that 64-bit values retain precision in JavaScript.

## Tests

```sh
go test ./...
go vet ./...
node --check web/app.js
```

The sweep holds capacity at 64 bytes and tests one, two, and four ways. The bundled conflict trace reports 10, 0, and 0 conflict misses. The JSON includes the hit and miss classes plus the same-capacity fully associative shadow count for each row.

The suite checks all four outcomes, deterministic eviction, same-capacity associativity, invalid and maximum-size traces, 64-bit addresses, the CLI sweep, and HTTP requests through the actual simulation handler.

[Engineering walkthrough](ENGINEERING.md) covers a reproducible comparison, the expected evidence, and the model boundary.
