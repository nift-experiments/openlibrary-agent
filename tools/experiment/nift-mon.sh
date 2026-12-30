#!/bin/bash
LOG=${NIFT_MON_LOG:-/root/out/nift-mon-$(date +%s).jsonl}
FS=${NIFT_MON_FS:-/}
start=$(date +%s.%N)
/root/bin/nift-4.24.0 "$@" &
pid=$!
peak=0
{
  printf '{"event":"start","t":0,"pid":%d,"args":%s}\n' "$pid" "$(python3 -c 'import json,sys; print(json.dumps(sys.argv[1:]))' "$@")"
} >> "$LOG" 2>/dev/null || true
while kill -0 "$pid" 2>/dev/null; do
  now=$(date +%s.%N)
  t=$(python3 -c "print(round($now-$start,3))" 2>/dev/null || echo 0)
  vals=$(awk '/VmRSS/{r=$2}/VmHWM/{h=$2}/VmSize/{v=$2}/Threads/{th=$2}/State/{s=$2} END{print r+0,h+0,v+0,th+0,s}' /proc/$pid/status 2>/dev/null)
  set -- $vals
  rss=${1:-0}; hwm=${2:-0}; vsz=${3:-0}; threads=${4:-0}; state=${5:-?}
  [ "$hwm" -gt "$peak" ] 2>/dev/null && peak=$hwm
  fs=$(df -B1 --output=itotal,iused,used,avail "$FS" 2>/dev/null | tail -1 | tr -s ' ' | tr ' ' ',')
  printf '{"t":%s,"rss_kib":%s,"hwm_kib":%s,"vsz_kib":%s,"threads":%s,"state":"%s","fs":"%s"}\n' "$t" "$rss" "$hwm" "$vsz" "$threads" "$state" "$fs" >> "$LOG"
  sleep 5
done
wait "$pid"; rc=$?
{
  printf '{"event":"exit","t":%s,"rc":%d,"peak_hwm_kib":%s}\n' "$(python3 -c "import time; print(round(time.time()-$start,3))")" "$rc" "$peak"
} >> "$LOG" 2>/dev/null || true
exit "$rc"
