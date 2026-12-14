| workflow | runner | n | queue median (p90) | first step median (p90) | total median (p90) | total min-max | failed |
|---|---|---|---|---|---|---|---|
| cibench-cli | mayfly | 1 | 8s (8s) | 10s (10s) | 634s (634s) | 634s-634s | 0 |

Median time per step phase, queue excluded. A test step that also compiles counts as tests.

| workflow | runner | n | setup and toolchains | dependencies | compile | tests | other | all steps | compile share |
|---|---|---|---|---|---|---|---|---|---|
| cibench-cli | mayfly | 1 | 3s | 8s | 95s | 513s | 2s | 621s | 15% |
