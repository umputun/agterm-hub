#!/bin/sh
# runs the tests of the page, or with 2/3 the second third of them
set -eu
cd "$(dirname "$0")"

part=${1:-1/1}
bin=$PWD/../.bin
mkdir -p "$bin"
go test -tags e2e -c -o "$bin/e2e.test" .

# neighbours take about the same time, so every nth test makes parts that end together
tests=$("$bin/e2e.test" -test.list . | awk -v part="${part%/*}" -v of="${part#*/}" 'NR % of == part % of' | paste -sd'|' -)
if [ -z "$tests" ]; then
    echo "no tests in part $part" >&2
    exit 1
fi
# the servers of all these tests make garbage faster than they grow
GOGC=400 exec "$bin/e2e.test" -test.run "^($tests)\$" -test.timeout 20m -test.artifacts -test.outputdir "$bin"
