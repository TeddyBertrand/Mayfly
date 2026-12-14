| workflow | runner | n | queue median (p90) | first step median (p90) | total median (p90) | total min-max | failed |
|---|---|---|---|---|---|---|---|
| cibench-cli | hosted | 1 | 3s (3s) | 6s (6s) | 554s (554s) | 554s-554s | 0 |
| cibench-cli | mayfly | 0 | 0s (0s) | 0s (0s) | 0s (0s) | 0s-0s | 1 |
| cibench-fd | hosted | 1 | 2s (2s) | 5s (5s) | 80s (80s) | 80s-80s | 0 |
| cibench-fd | mayfly | 1 | 7s (7s) | 11s (11s) | 85s (85s) | 85s-85s | 0 |
| cibench-vue | hosted | 1 | 2s (2s) | 5s (5s) | 87s (87s) | 87s-87s | 0 |
| cibench-vue | mayfly | 1 | 8s (8s) | 13s (13s) | 96s (96s) | 96s-96s | 0 |
| cibench-pydantic | hosted | 1 | 3s (3s) | 5s (5s) | 169s (169s) | 169s-169s | 0 |
| cibench-pydantic | mayfly | 1 | 9s (9s) | 13s (13s) | 176s (176s) | 176s-176s | 0 |

Median time per step phase, queue excluded. A test step that also compiles counts as tests.

| workflow | runner | n | setup and toolchains | dependencies | compile | tests | other | all steps | compile share |
|---|---|---|---|---|---|---|---|---|---|
| cibench-cli | hosted | 1 | 29s | 0s | 227s | 290s | 4s | 550s | 41% |
| cibench-fd | hosted | 1 | 2s | 0s | 50s | 21s | 2s | 75s | 67% |
| cibench-fd | mayfly | 1 | 13s | 0s | 45s | 15s | 1s | 74s | 61% |
| cibench-vue | hosted | 1 | 11s | 9s | 0s | 59s | 3s | 82s | 0% |
| cibench-vue | mayfly | 1 | 8s | 9s | 0s | 63s | 2s | 82s | 0% |
| cibench-pydantic | hosted | 1 | 4s | 55s | 0s | 84s | 21s | 164s | 0% |
| cibench-pydantic | mayfly | 1 | 4s | 51s | 0s | 90s | 17s | 162s | 0% |
