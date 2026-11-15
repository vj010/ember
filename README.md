# ember

An LSM-tree key-value database written from scratch in Go (no dependencies beyond the standard library).

## Status
Work in progress. Implemented: record encoding, write-ahead log with fsync policies, crash recovery,
skiplist memtable with tombstones and ordered iteration.
Next: SSTables, flush, compaction, Bloom filters, Redis-compatible server.

## Design (so far)
- Records: `[crc32][keyLen][valueLen][kind][key][value]`, CRC32-Castagnoli, uvarint lengths.
- Durability: `SyncAlways` / `SyncNever`; recovery replays until the first bad record and truncates the torn tail.
- Memtable: skiplist, expected O(log n), tombstones for deletes.

## Numbers
Intel i7-14700HX, Linux amd64, Go 1.24.2, `-benchtime=100000x`.

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| Log append, `SyncNever` | 715 | 160 | 4 |
| Log append, `SyncAlways` | 4,195,525 | 160 | 4 |
| Skiplist `Put` | 1,130 | 554 | 6 |
| Skiplist `Get` | 804 | 1 | 1 |
| Skiplist `Seek` (hot cache) | 550 | 0 | 0 |
| Skiplist iterate, 100k entries | 741,955 | 0 | 0 |

- `fsync` dominates durable write latency: `SyncAlways` is about 5,900x slower than a buffered append.
- Timings vary by roughly 10% between runs; allocation counts are stable.
- `Seek` cycles through 1,024 keys, so it is a best case. `Get` uses random keys across the full list.

## Testing
- Crash simulation: the log is cut at every byte offset and recovery must return exactly the complete records.
- Model-based tests compare the skiplist against a Go map under random operations.
- Fuzzing: `go test -fuzz=FuzzDecodeRecord -fuzztime=30s`
- `go test -race ./...`

## Run it
    go test ./...
    go test -run xxx -bench . -benchmem

## Optimization Notes
- Pre-sizing the predecessor slice in `Put` reduced allocations from 10 to 6 per call (679 → 554 B/op).
- The iterator returns the stored key and value slices without copying, so a full walk allocates nothing
  (checked by `TestIteratorDoesNotAllocate`). `Get` still returns a copy.