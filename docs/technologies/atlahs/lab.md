# ATLAHS: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Run the bounded paired case study

```bash
python3 tests/atlahs_checks.py
bin/atlahs-case-study.sh
cat /srv/vdc/atlahs-case-study.verdict
```

Reserve 8 GiB and four CPUs for roughly 40 minutes. Preserve prior logs first. Expect zero failures, all three simulator exits zero, nonempty outputs and oom_killed: false. The wrapper removes its own container; retain logs and simulation inputs. The full quick test is not part of this lab.
