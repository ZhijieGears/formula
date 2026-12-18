package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ZhijieGears/gearkit/go/datapack"
)

func newEngine(t *testing.T) *Engine {
	t.Helper()
	manifest, err := os.ReadFile(filepath.Join("..", "gear.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := datapack.Install(dir, manifest); err != nil {
		t.Fatal(err)
	}
	wasm, err := os.ReadFile(filepath.Join(dir, "formulon.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(wasm, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e
}

func formulas(texts ...string) *Request {
	s := Sheet{Name: "Sheet1"}
	for i, f := range texts {
		s.Cells = append(s.Cells, Cell{Row: uint32(i), Kind: Formula, Text: f})
	}
	return &Request{Profile: "win-365-en_US", Sheets: []Sheet{s}}
}

// TestPoolIsGearkits guards the shared pool: one compilation cache per process, GEAR_WASM_CACHE and calls stopped
// with their context come only with gearkit's wasmpool
// (https://github.com/ZhijieGears/gearkit/blob/go/v0.8.0/README.md, section WebAssembly).
func TestPoolIsGearkits(t *testing.T) {
	if got := reflect.TypeFor[Engine]().Field(0).Type.Elem().PkgPath(); got != "github.com/ZhijieGears/gearkit/go/wasmpool" {
		t.Errorf("the engine's pool comes from %s, want gearkit's wasmpool", got)
	}
}

// TestCalcReturnsWhenItsContextEnds runs a workbook that takes about 2 s (three MAKEARRAY of a million LAMBDA calls,
// about 0.7 s each) under a deadline already past and under one of 100 ms on a pool of one instance: Calc returns
// the context's error within the budget, and the next call waits for the slot and works on a new instance.
func TestCalcReturnsWhenItsContextEnds(t *testing.T) {
	e := newEngine(t)
	long := formulas(slices.Repeat([]string{"=SUM(MAKEARRAY(1000,1000,LAMBDA(r,c,r*c)))"}, 3)...)
	for _, d := range []time.Duration{-time.Second, 100 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		start := time.Now()
		res, err := e.Calc(ctx, long)
		took := time.Since(start)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || res != nil {
			t.Errorf("deadline %v: got %v, %v; want context.DeadlineExceeded and no result", d, res, err)
		}
		if took > max(d, 0)+200*time.Millisecond {
			t.Errorf("deadline %v: returned after %v", d, took)
		}
		res, err = e.Calc(context.Background(), formulas("=1+2"))
		if err != nil {
			t.Fatalf("after deadline %v: %v", d, err)
		}
		if c := res.Sheets[0].Cells[0]; c.Type != Number || c.Num != 3 {
			t.Errorf("after deadline %v: =1+2 gave %+v", d, c)
		}
	}
}
