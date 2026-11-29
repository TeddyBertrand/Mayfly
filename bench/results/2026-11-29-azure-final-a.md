| workflow | runner | n | queue median (p90) | first step median (p90) | total median (p90) | total min-max | failed |
|---|---|---|---|---|---|---|---|
| go-build | hosted | 10 | 3s (3s) | 5s (6s) | 44.5s (53s) | 39s-53s | 0 |
| go-build | mayfly | 10 | 2s (2s) | 5s (5s) | 46s (47s) | 45s-48s | 0 |
| npm-test | hosted | 10 | 3s (3s) | 5.5s (6s) | 16s (23s) | 9s-23s | 0 |
| npm-test | mayfly | 10 | 2s (2s) | 5s (5s) | 13s (13s) | 12s-13s | 0 |
| go-build-cached | hosted | 10 | 2s (3s) | 4s (5s) | 17s (20s) | 11s-20s | 0 |
| go-build-cached | mayfly | 10 | 1.5s (2s) | 5s (5s) | 13s (14s) | 12s-14s | 0 |
| npm-test-cached | hosted | 10 | 3s (3s) | 5s (6s) | 14s (22s) | 10s-24s | 0 |
| npm-test-cached | mayfly | 10 | 2s (2s) | 5s (5s) | 13s (14s) | 12s-14s | 0 |
