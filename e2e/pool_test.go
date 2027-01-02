//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/mxschmitt/playwright-go"
)

var (
	pages *pool
	turns chan struct{} // room for the tests that run at once
)

// keptPages is how many empty pages of one kind wait for the next test.
const keptPages = 20

// apart keeps a page from the user's screen and clipboard: a headless WebKit opens the real menu of the Mac for a right
// click the page leaves alone, and copies to the real clipboard. Tests read them as window.native and window.copied.
const apart = `
  addEventListener('contextmenu', () => { window.asked = true; }, true);
  addEventListener('contextmenu', (e) => { window.native = !e.defaultPrevented; e.preventDefault(); });
  if (navigator.clipboard) {
    navigator.clipboard.writeText = async (text) => { window.copied = text; };
    navigator.clipboard.write = async (items) => { window.copied = items; };
  }`

// loops keeps in window.loops what led to a resize observer loop: webkit's error names no element. Sizes are measured only
// after the error, since a measure in the observer would settle the layout and could hide the loop.
const loops = `
  (() => {
    window.loops = [];
    const told = [], watched = new Set(), Observer = window.ResizeObserver;
    const inner = (n) => {
      const css = getComputedStyle(n), sum = (...names) => names.reduce((all, name) => all + parseFloat(css[name]), 0);
      const bar = n.offsetWidth - n.clientWidth - sum('borderLeftWidth', 'borderRightWidth');
      return (n.clientWidth - sum('paddingLeft', 'paddingRight')) + 'x' + (n.clientHeight - sum('paddingTop', 'paddingBottom')) + ' bar ' + bar + ' scroll ' + n.scrollHeight;
    };
    window.ResizeObserver = class extends Observer {
      constructor(run) {
        super((entries, own) => {
          told.push(performance.now().toFixed() + ' ms: ' + entries.map((e) => e.target.id + ' ' + e.contentRect.width + 'x' + e.contentRect.height).join(', '));
          if (told.length > 8) told.shift();
          run(entries, own);
        });
      }
      observe(n, ...more) { watched.add(n); super.observe(n, ...more); }
    };
    addEventListener('error', (e) => {
      if (!e.message.includes('ResizeObserver loop')) return;
      const now = [...watched].filter((n) => n.clientHeight).map((n) => n.id + ' ' + inner(n));
      window.loops.push([...told, performance.now().toFixed() + ' ms, the loop in ' + innerWidth + 'x' + innerHeight + ': ' + now.join(', ')].join('\n'));
    });
  })();`

// kind is what a page cannot change once it is open.
type kind struct {
	zone  string // "" for that of this machine
	touch bool
	scale float64 // pixels for each point, 0 for one
}

// pool has the browsers and the pages between two tests: WebKit takes longer to open one than most tests take.
type pool struct {
	browsers []*browser

	mu   sync.Mutex
	free map[kind][]*tab
}

// browser starts with its first page. Each has a driver of its own, whose one thread would hold up all the others.
type browser struct {
	start sync.Once
	pw    *playwright.Playwright
	real  playwright.Browser
	err   error
	open  int // its pages, guarded by the pool
}

// tab is a page of a browser that goes from test to test.
type tab struct {
	playwright.Page
	kind kind
	of   *browser

	mu     sync.Mutex
	errors []string
}

func newPool(size int) *pool {
	p := &pool{free: map[kind][]*tab{}}
	for range size {
		p.browsers = append(p.browsers, &browser{})
	}
	return p
}

func (p *pool) take(k kind) (*tab, error) {
	p.mu.Lock()
	if free := p.free[k]; len(free) > 0 {
		res := free[len(free)-1]
		p.free[k] = free[:len(free)-1]
		p.mu.Unlock()
		return res, nil
	}
	b := slices.MinFunc(p.browsers, func(x, y *browser) int { return x.open - y.open })
	b.open++
	p.mu.Unlock()
	return b.page(k)
}

func (p *pool) give(t *tab) {
	p.mu.Lock()
	if len(p.free[t.kind]) < keptPages {
		p.free[t.kind] = append(p.free[t.kind], t)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	p.drop(t)
}

// drop closes a page that something of its test would stay in.
func (p *pool) drop(t *tab) {
	p.mu.Lock()
	t.of.open--
	p.mu.Unlock()
	_ = t.Context().Close()
}

func (p *pool) close() error {
	var errs []error
	for _, b := range p.browsers {
		if b.pw != nil {
			errs = append(errs, b.real.Close(), b.pw.Stop())
		}
	}
	return errors.Join(errs...)
}

func (b *browser) page(k kind) (*tab, error) {
	b.start.Do(func() {
		pw, err := playwright.Run()
		if err != nil {
			b.err = fmt.Errorf("start the driver, which e2e/install.sh installs: %w", err)
			return
		}
		if b.real, b.err = pw.WebKit.Launch(); b.err == nil {
			b.pw = pw
		}
	})
	if b.err != nil {
		return nil, b.err
	}
	// what turns and blinks is drawn 60 times a second in each page
	// the page writes dates as the region of its reader does, and that of this machine can be any
	opts := playwright.BrowserNewContextOptions{Locale: new("en-US"), IsMobile: &k.touch, HasTouch: &k.touch, ReducedMotion: playwright.ReducedMotionReduce}
	if k.zone != "" {
		opts.TimezoneId = &k.zone
	}
	if k.scale > 0 {
		opts.DeviceScaleFactor = &k.scale
	}
	life, err := b.real.NewContext(opts)
	if err != nil {
		return nil, fmt.Errorf("open a context: %w", err)
	}
	life.SetDefaultTimeout(float64(patience.Milliseconds()))
	if err = life.AddInitScript(playwright.Script{Content: new(apart)}); err != nil {
		return nil, fmt.Errorf("keep a page apart: %w", err)
	}
	if err = life.AddInitScript(playwright.Script{Content: new(loops)}); err != nil {
		return nil, fmt.Errorf("record resize loops: %w", err)
	}
	page, err := life.NewPage()
	if err != nil {
		return nil, fmt.Errorf("open a page: %w", err)
	}
	t := &tab{Page: page, kind: k, of: b}
	page.OnPageError(func(err error) {
		// webkit has the same words for a request to another address and for one of the page itself that its reload cut off
		own, _ := url.Parse(page.URL())
		if strings.Contains(err.Error(), "/"+own.Host+"/api/") && strings.HasSuffix(err.Error(), "due to access control checks.") {
			return
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		t.errors = append(t.errors, err.Error())
	})
	return t, nil
}

// wrong are the errors of the page since the last call.
func (t *tab) wrong() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	res := t.errors
	t.errors = nil
	return res
}

// leave empties the page for the next test. It is false when something of this one would stay.
func (t *tab) leave() bool {
	for _, other := range t.Context().Pages() {
		if other != t.Page {
			_ = other.Close()
		}
	}
	_, err := t.Goto("about:blank", playwright.PageGotoOptions{WaitUntil: playwright.WaitUntilStateCommit})
	// a button or a key still held changes the next click
	return errors.Join(err, t.Mouse().Up(), t.Keyboard().Up("Shift"), t.Keyboard().Up("Meta"), t.Mouse().Move(0, 0)) == nil
}
