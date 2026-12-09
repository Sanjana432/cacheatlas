# Engineering walkthrough

## Reproduce the comparison

Use the [README setup](README.md) to start the bundled demo and run the checks.

Replay the conflict trace with four direct-mapped sets, then with two sets and two ways at the same line size.

## Verify the result

The two-way design removes ten conflict misses at the same capacity. Run the README sweep command to compare every supported associativity at that capacity, then verify one eviction against its set, tag, and fully associative shadow result.

## Explain the tradeoff

The shadow cache separates conflict from capacity under the modeled LRU policy. This trace estimates misses and leaves out out-of-order execution, prefetchers, and latency hiding.
