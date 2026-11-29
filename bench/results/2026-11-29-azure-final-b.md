| workflow | runner | n | queue median (p90) | first step median (p90) | total median (p90) | total min-max | failed |
|---|---|---|---|---|---|---|---|
| go-build | hosted | 10 | 3s (3s) | 5s (6s) | 42.5s (54s) | 32s-54s | 0 |
| go-build | mayfly | 10 | 2s (2s) | 5s (5s) | 46s (47s) | 45s-47s | 0 |
| npm-test | hosted | 10 | 2s (3s) | 4s (5s) | 11.5s (17s) | 8s-18s | 0 |
| npm-test | mayfly | 10 | 2s (2s) | 5s (5s) | 13s (13s) | 12s-13s | 0 |
| go-build-cached | hosted | 10 | 2.5s (3s) | 4s (5s) | 15.5s (18s) | 10s-21s | 0 |
| go-build-cached | mayfly | 10 | 2s (2s) | 5s (5s) | 13s (14s) | 13s-14s | 0 |
| npm-test-cached | hosted | 10 | 2s (3s) | 4s (5s) | 12.5s (19s) | 9s-22s | 0 |
| npm-test-cached | mayfly | 10 | 2s (2s) | 5s (5s) | 13s (13s) | 12s-14s | 0 |
