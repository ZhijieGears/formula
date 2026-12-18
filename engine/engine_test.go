package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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

// TestCalcStopsWithItsContext runs a workbook that takes seconds (ten MAKEARRAY of a million LAMBDA calls, about
// 0.7 s each) under a deadline already past and under one of 100 ms: Formulon stops with the context's error
// within the budget, and the next call works on a new instance.
func TestCalcStopsWithItsContext(t *testing.T) {
	e := newEngine(t)
	long := make([]string, 10)
	for i := range long {
		long[i] = "=SUM(MAKEARRAY(1000,1000,LAMBDA(r,c,r*c)))"
	}
	for _, d := range []time.Duration{-time.Second, 100 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		start := time.Now()
		_, err := e.Calc(ctx, formulas(long...))
		took := time.Since(start)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("deadline %v: got %v, want context.DeadlineExceeded", d, err)
		}
		if took > max(d, 0)+time.Second {
			t.Errorf("deadline %v: returned after %v", d, took)
		}
		res, err := e.Calc(context.Background(), formulas("=1+2"))
		if err != nil {
			t.Fatalf("after deadline %v: %v", d, err)
		}
		if c := res.Sheets[0].Cells[0]; c.Type != Number || c.Num != 3 {
			t.Errorf("after deadline %v: =1+2 gave %+v", d, c)
		}
	}
}
