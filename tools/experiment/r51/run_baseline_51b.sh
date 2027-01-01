#!/bin/bash
set -euo pipefail
SNAP=$1          # oct or nov
PROJ=$2
RAW=$3
OUTIMG=$4
CTXDIR=${5:-}
NIFT=/mnt/out/bin/nift-4.25.0
LOGDIR=/mnt/out/logs
BIN=$PROJ/.build/ol-prepare
mkdir -p "$LOGDIR" "$PROJ/verification/out" "$PROJ/shared/generated"
echo "[baseline $SNAP] start $(date -u +%FT%TZ)"
rm -rf "$PROJ"
mkdir -p "$PROJ"
tar xzf /mnt/out/code-agent.tgz -C "$PROJ"
PROJ="$PROJ" python3 -c "import json,os; from pathlib import Path; [ (lambda p: (lambda d: (d['config'].__setitem__('template-engine','vm-strict'), p.write_text(json.dumps(d,indent=2)+chr(10))))(json.loads(p.read_text())))(Path(os.environ['PROJ'])/x/'.nift/config.json') for x in ('works-and-authors','editions') ]"
mkdir -p "$PROJ/works-and-authors/generated/data" "$PROJ/editions/generated/data"
if [ -n "$CTXDIR" ]; then
  rm -rf "$CTXDIR/wa" "$CTXDIR/ed"; mkdir -p "$CTXDIR/wa" "$CTXDIR/ed"
  ln -sfn "$CTXDIR/wa" "$PROJ/works-and-authors/generated/data/compact"
  ln -sfn "$CTXDIR/ed" "$PROJ/editions/generated/data/compact"
fi
mkdir -p "$OUTIMG/wa" "$OUTIMG/ed"
rm -rf "$OUTIMG/wa"/* "$OUTIMG/ed"/*
cp -a "$PROJ/works-and-authors/public/assets" "$OUTIMG/wa/"
cp -a "$PROJ/editions/public/assets" "$OUTIMG/ed/"
rm -rf "$PROJ/works-and-authors/public" "$PROJ/editions/public"
ln -s "$OUTIMG/wa" "$PROJ/works-and-authors/public"
ln -s "$OUTIMG/ed" "$PROJ/editions/public"
mkdir -p "$PROJ/.build"
cp /mnt/out/bin/ol51-prepare "$BIN"
touch "$BIN"
chmod +x "$BIN"

run_stage() {
  local name=$1; shift
  echo "[baseline $SNAP] START $name $(date -u +%FT%TZ)"
  local t0=$(date +%s)
  if ! /usr/bin/time -v -o "$LOGDIR/$SNAP-$name.time" "$@" > "$LOGDIR/$SNAP-$name.out" 2> "$LOGDIR/$SNAP-$name.err"; then
    echo "[baseline $SNAP] FAIL $name"; tail -30 "$LOGDIR/$SNAP-$name.err"; tail -30 "$LOGDIR/$SNAP-$name.out"; exit 1
  fi
  local t1=$(date +%s); echo "[baseline $SNAP] END $name rc=0 wall=$((t1-t0))s $(date -u +%FT%TZ)"
}

run_stage prepare "$BIN" prepare --root "$PROJ" --mode agent --raw "$RAW" --redirects-dir "$RAW" --projects both --workers 4 --bucket-workers 4 --partitions 5 --partition 0 --report "$PROJ/benchmarks/out/prepare-p0.json"
run_stage search python3 "$PROJ/tools/build_search.py" --shards 8 --workers 4
run_stage sitemaps python3 "$PROJ/tools/build_sitemaps.py" --workers 4
export NIFT_VM_TEMPLATES=require
cd "$PROJ/works-and-authors"
run_stage nift_wa "$NIFT" build --all
cd "$PROJ/editions"
run_stage nift_ed "$NIFT" build --all
cd /mnt/out
run_stage verify "$BIN" verify --root "$PROJ" --mode agent --walk-outputs --partitions 5 --partition 0 --families works,authors,books --workers 4 --sample 120 --out "$PROJ/verification/out/verify-go-p0.json"
AUD=/mnt/out/audit/$SNAP-routes
rm -rf "$AUD"; mkdir -p "$AUD/p0"
ln -s "$PROJ/works-and-authors" "$AUD/p0/works-and-authors"
ln -s "$PROJ/editions" "$AUD/p0/editions"
run_stage sourcecheck "$BIN" sourcecheck --raw "$RAW" --routes "$AUD" --partitions 5 --partition 0 --out "$LOGDIR/$SNAP-sourcecheck.json"
run_stage sqlite python3 "$PROJ/tools/experiment/check_sqlite_identity.py" --root "$PROJ" --out "$LOGDIR/$SNAP-sqlite-identity.json" --partition 0 --partitions 5
echo "[baseline $SNAP] COMPLETE $(date -u +%FT%TZ)"
