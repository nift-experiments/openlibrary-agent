#!/bin/bash
set +e
LOG=/root/out/r4-central.log
exec >> "$LOG" 2>&1
echo "CENTRAL START $(date -u +%FT%TZ)"
# wait all hosts success/failure markers
IP4=172.232.182.58
ok=1
while true; do
  done=0; fail=0
  for k in 0 1 2 3 4; do
    if [ "$k" = "0" ]; then
      [ -f /root/out/r4-task-p0.SUCCESS ] && done=$((done+1)); [ -f /root/out/r4-task-p0.FAILED ] && fail=1
    else
      case $k in 1) ip=172.238.33.10;; 2) ip=172.232.190.64;; 3) ip=172.234.253.12;; 4) ip=172.232.182.58;; esac
      r=$(ssh -i /root/.ssh/key4 -p 443 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR root@$ip "test -f /root/out/r4-task-p${k}.SUCCESS && echo OK || (test -f /root/out/r4-task-p${k}.FAILED && echo FAIL || echo WAIT)" 2>/dev/null)
      [ "$r" = "OK" ] && done=$((done+1)); [ "$r" = "FAIL" ] && fail=1
    fi
  done
  if [ $fail -eq 1 ]; then echo CENTRAL_FAILED_BUILD; echo FAILED > /root/out/r4-central.done; exit 1; fi
  [ $done -eq 5 ] && break
  sleep 30
done
echo "ALL_BUILD_SUCCESS $(date -u +%FT%TZ)"
# wait local tests a
while [ ! -f /root/out/r4-local-tests-a.done ]; do sleep 20; done
echo "LOCAL_TESTS_DONE"
# wait backends
for k in 0 1 2 3 4; do
 while ! grep -q '^UP$' /root/out/backend-p${k}.UP 2>/dev/null; do sleep 10; done
done
echo "BACKENDS_UP"
# copy routes and links from other hosts
rm -rf /mnt/out/allroutes /mnt/out/alllinks
mkdir -p /mnt/out/allroutes /mnt/out/alllinks
for k in 0 1 2 3 4; do
  mkdir -p /mnt/out/allroutes/p$k
  if [ "$k" = "0" ]; then
    cp -r /mnt/out/routes-r4-p0/. /mnt/out/allroutes/p0/
    cp /mnt/out/links-r4-p0.json /mnt/out/alllinks/p0.json
  else
    case $k in 1) ip=172.238.33.10;; 2) ip=172.232.190.64;; 3) ip=172.234.253.12;; 4) ip=172.232.182.58;; esac
    ssh -i /root/.ssh/key4 -p 443 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR root@$ip "tar cf - -C /mnt/out/routes-r4-p${k} ." | tar xf - -C /mnt/out/allroutes/p$k
    ssh -i /root/.ssh/key4 -p 443 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR root@$ip "cat /mnt/out/links-r4-p${k}.json" > /mnt/out/alllinks/p${k}.json
  fi
done
echo "COPIED_ROUTES"
# sourcecheck and linkcheck (bounded memory, full route identity vs raw source)
/root/bin/ol-prepare-r4 sourcecheck --raw /mnt/out/raw/ol_dump_2026-11-30 --routes /mnt/out/allroutes --partitions 5 --out /root/out/r4-sourcecheck.json > /root/out/r4-sourcecheck.log 2>&1
echo "SOURCECHECK_RC=$?"
/root/bin/ol-prepare-r4 linkcheck --routes /mnt/out/allroutes --links-dir /mnt/out/alllinks --partitions 5 --out /root/out/r4-linkcheck.json > /root/out/r4-linkcheck.log 2>&1
echo "LINKCHECK_RC=$?"
# start unified router
rm -f /root/out/r4-router.ready
nohup python3 /root/in/r4_router.py --backends http://172.238.35.233:8090,http://172.238.33.10:8090,http://172.232.190.64:8090,http://172.234.253.12:8090,http://172.232.182.58:8090 --public-base https://openlibrary.lab.nift.dev --host 0.0.0.0 --port 8080 > /root/out/r4-router.log 2>&1 &
for i in $(seq 1 60); do
 if python3 -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8080/health',timeout=2).status)" >/dev/null 2>&1; then echo UP > /root/out/r4-router.ready; break; fi
 sleep 2
done
echo "ROUTER_READY=$(cat /root/out/r4-router.ready 2>/dev/null)"
# unified tests
python3 /root/in/r4_unified_tests.py > /root/out/r4-unified-tests.log 2>&1
echo "UNIFIED_RC=$?"
echo "CENTRAL_DONE $(date -u +%FT%TZ)" > /root/out/r4-central.done
