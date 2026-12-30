#!/bin/bash
set +e
K=$1
ROOT=/mnt/out/projects/ol-agent-p${K}of5/openlibrary-agent
while [ ! -f /root/out/r4-task-p${K}.done ]; do sleep 30; done
sleep 2
REPORT="$ROOT/benchmarks/out/build-p${K}.json"
VER="$ROOT/verification/out/verify-go-p${K}.json"
SQL="/root/out/sqlite-identity-p${K}.json"
python3 - "$REPORT" "$VER" "$SQL" <<'PY' > /root/out/r4-task-p${K}.status.txt 2>&1
import json,sys,os
rep,ver,sql=sys.argv[1:4]
ok=False; reason=[]
try:
 r=json.load(open(rep)); reason.append('build_report_ok')
 try:
  v=json.load(open(ver)); reason.append('verify_ok='+str(v.get('ok')))
  if v.get('ok') is True: ok=True
 except Exception as e: reason.append('verify_missing')
 try:
  s=json.load(open(sql)); reason.append('sqlite_ok='+str(s.get('ok')))
  if s.get('ok') is not True: ok=False
 except Exception as e: ok=False; reason.append('sqlite_missing')
except Exception as e:
 ok=False; reason.append('build_report_missing:'+str(e))
print(json.dumps({'ok':ok,'reasons':reason}))
sys.exit(0 if ok else 1)
PY
RC=$?
if [ $RC -eq 0 ] && [ -s "$REPORT" ]; then
 echo SUCCESS > /root/out/r4-task-p${K}.SUCCESS
else
 echo FAILED > /root/out/r4-task-p${K}.FAILED
 tail -100 /root/out/r4-task-p${K}.log >> /root/out/r4-task-p${K}.status.txt 2>/dev/null
 exit 0
fi
if [ "$K" = "0" ]; then
 bash /root/in/r4_local_tests_a.sh
fi
rm -f /root/out/backend-p${K}.UP
nohup python3 /root/in/r4_backend.py --partition "$K" --partitions 5 --wa-public "$ROOT/works-and-authors/public" --ed-public "$ROOT/editions/public" --search-root "/mnt/xfs/p${K}/search" --redirects "$ROOT/shared/generated/redirects.tsv.gz" --sitemaps "$ROOT/shared/generated/sitemaps" --host 0.0.0.0 --port 8090 > /root/out/backend-p${K}.log 2>&1 &
BPID=$!
echo $BPID > /root/out/backend-p${K}.pid
for i in $(seq 1 60); do
 if python3 -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8090/health',timeout=2).status)" >/dev/null 2>&1; then echo UP > /root/out/backend-p${K}.UP; break; fi
 sleep 2
done
if [ "$K" = "0" ]; then
 touch /root/out/r4-local-tests-a.done 2>/dev/null || true
 nohup bash /root/in/r4_central.sh > /root/out/r4-central.log 2>&1 &
fi
