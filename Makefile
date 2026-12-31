TAG=$(shell git describe --tags --abbrev=0 --exact-match 2>/dev/null)
BRANCH=$(if $(TAG),$(TAG),$(shell git rev-parse --abbrev-ref HEAD 2>/dev/null))
HASH=$(shell git rev-parse --short=7 HEAD 2>/dev/null)
TIMESTAMP=$(shell TZ=UTC0 git log -1 --date=format-local:%Y%m%dT%H%M%S --format=%cd HEAD 2>/dev/null)
GIT_REV=$(shell printf "%s-%s-%s" "$(BRANCH)" "$(HASH)" "$(TIMESTAMP)")
REV=$(if $(filter --,$(GIT_REV)),latest,$(GIT_REV))

# both are C as Go: to check it as well takes most of the time of the tests and finds nothing of ours. The driver above
# them stays in: it shares the code of sync.Map with the hub, which would then report races that are none
RACE=-race -gcflags=modernc.org/sqlite/lib=-race=false -gcflags=modernc.org/libc=-race=false

all: test build

# mv gives the new binary an inode of its own: cp would rewrite the one a running server was
# started from, and macOS then refuses to run that file
build:
	go build -ldflags "-X main.revision=$(REV) -s -w" -o .bin/agterm-hub.tmp ./app/agterm-hub
	mv -f .bin/agterm-hub.tmp .bin/agterm-hub

# four cores at most, one for each package, so that other work goes on beside it: more of them make it dearer and no faster
test:
	mkdir -p .bin
	GOMAXPROCS=1 go test $(RACE) -p 4 -coverprofile=.bin/coverage.out ./...
	grep -v "/mocks/" .bin/coverage.out > .bin/coverage_no_mocks.out
	go tool cover -func=.bin/coverage_no_mocks.out

e2e:
	rm -rf .bin/_artifacts
	e2e/test.sh $(PART)

e2e-install:
	e2e/install.sh

lint:
	golangci-lint run --max-issues-per-linter=0 --max-same-issues=0

.PHONY: all build test e2e e2e-install lint
