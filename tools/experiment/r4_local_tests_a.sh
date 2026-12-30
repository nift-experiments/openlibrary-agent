#!/bin/bash
set +e
LOG=/root/out/r4-local-tests-a.log
ROOT=/mnt/out/projects/ol-agent-p0of5/openlibrary-agent
RAW=/mnt/out/raw/ol_dump_2026-11-30
{
 echo "START $(date -u +%FT%TZ)"
 NIFT_BIN=/root/bin/nift-4.24.0 timeout 300 python3 "$ROOT/tools/bench_targeted.py" --samples 3 --report "$ROOT/benchmarks/out/targeted-r4-p0.json"
 echo "TARGETED_RC=$?"
 timeout 300 python3 /root/in/e2e_author_r4.py --root "$ROOT" --project works-and-authors --raw "$RAW" --out /root/out/e2e-r4-p0.json
 echo "E2E_RC=$?"
 timeout 1800 python3 /root/in/bench_r4_batches.py --root "$ROOT" --partition 0 --partitions 5 --raw "$RAW" --sizes 1,10,100,1000 --out /root/out/batches-r4-p0.json
 echo "BATCHES_RC=$?"
 echo "DONE $(date -u +%FT%TZ)"
} > "$LOG" 2>&1
echo DONE > /root/out/r4-local-tests-a.done
