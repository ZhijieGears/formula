// Package engine runs formulon.wasm, Formulon v0.19.0 built for WebAssembly by data/formulon/build.sh with the glue
// of data/formulon/glue.cpp, through gearkit's wasmpool. The glue's comment defines the binary request and result
// read and written here.
package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/ZhijieGears/gearkit/go/wasmpool"
	"github.com/tetratelabs/wazero"
)

// Kinds of a request cell, as data/formulon/glue.cpp reads them.
const (
	Empty   = 0
	Number  = 1
	String  = 2
	Boolean = 3
	Error   = 4
	Formula = 5
	Array   = 6
)

// Other is the type of a result cell holding neither a number, a string, a boolean nor an error (a picture), as
// data/formulon/glue.cpp writes it.
const Other = 5

type Cell struct {
	Row, Col         uint32
	Kind             uint8
	Num              float64
	Text             string
	Bool             bool
	LastRow, LastCol uint32
}

type Sheet struct {
	Name  string
	Cells []Cell
}

type Name struct{ Name, Sheet, Value string }

type Request struct {
	// Profile is Formulon's Excel profile id (win-365-en_US: src/excel_profile.h of Formulon v0.19.0).
	Profile      string
	File         []byte
	HasFile      bool
	Date1904     *bool
	Iteration    bool
	SetIteration bool
	MaxCount     uint32
	MaxChange    float64
	ReturnFile   bool
	Sheets       []Sheet
	Names        []Name
}

type Spill struct{ FirstRow, FirstCol, LastRow, LastCol uint32 }

type ResultCell struct {
	Row, Col uint32
	Type     uint8
	Num      float64
	Text     string
	Bool     bool
	Formula  string
	Spill    *Spill
}

type ResultSheet struct {
	Name  string
	Cells []ResultCell
}

type Ref struct{ Sheet, Row, Col uint32 }

type Result struct {
	Date1904 bool
	Sheets   []ResultSheet
	Circular []Ref
	Names    []string
	File     []byte
}

// ErrLoad is a file Formulon cannot read; ErrApply a request whose cells or names it refuses (a formula that does
// not parse, a sheet name Excel does not allow): status 1 and 2 of data/formulon/glue.cpp, whose messages carry
// Formulon's.
var (
	ErrLoad  = errors.New("the workbook cannot be read")
	ErrApply = errors.New("the request cannot be applied to the workbook")
)

// maxKeptMemory is the linear memory past which an instance is closed after a call instead of going back to the
// pool: WebAssembly memory never shrinks (WebAssembly Core Specification 2.0, memory.grow only grows), so one large
// workbook would otherwise hold its peak in every instance that ever served one.
const maxKeptMemory = 256 << 20

var errDrop = errors.New("instance past maxKeptMemory")

type Engine struct {
	pool *wasmpool.Pool
	// functions are the availability of each function Formulon's catalog knows (fm_function_availability_t of
	// Formulon v0.19.0's src/c_api/formulon_c.h): 0 implemented, 2 bound to a host environment, 3 a stub.
	functions map[string]uint8
}

func New(wasm []byte, instances int) (*Engine, error) {
	p, err := wasmpool.New(wasm, wasmpool.Config{
		Name: "formulon.wasm", Alloc: "fx_alloc", Free: "fx_free",
		Exports: []string{"fx_calc", "fx_functions", "fx_result", "fx_result_len"}, Instances: instances,
		Host: hostUTCOffset, System: true,
	})
	if err != nil {
		return nil, err
	}
	e := &Engine{pool: p, functions: map[string]uint8{}}
	if err := p.With(context.Background(), nil, func(in *wasmpool.Instance) error {
		b, err := call(context.Background(), in, "fx_functions")
		if err != nil {
			return err
		}
		r := reader{b: b}
		n := r.u32()
		for range n {
			name := r.str()
			e.functions[name] = r.u8()
		}
		return r.err
	}); err != nil {
		_ = p.Close(context.Background())
		return nil, err
	}
	return e, nil
}

func (e *Engine) Close(ctx context.Context) error { return e.pool.Close(ctx) }

// Unsupported tells whether name (upper case, without the _xlfn. prefix) is an Excel function Formulon knows but
// does not calculate: one bound to a host environment it does not have, or a stub (Formulon v0.19.0
// fm_function_availability_t).
func (e *Engine) Unsupported(name string) bool { return e.functions[name] >= 2 }

// hostUTCOffset answers formulon.wasm's env.formulon_host_utc_offset: the local time zone's offset from UTC in
// seconds at a Unix time, which NOW and TODAY add to the wall clock (Formulon v0.19.0 src/utils/date_time.cpp, built
// with FORMULON_WASM_HOST_UTC_OFFSET by data/formulon/build.sh), as a native build's localtime_r would.
func hostUTCOffset(ctx context.Context, rt wazero.Runtime) error {
	_, err := rt.NewHostModuleBuilder("env").NewFunctionBuilder().
		WithFunc(func(_ context.Context, unix int64) int32 {
			_, off := time.Unix(unix, 0).Zone()
			return int32(off) //nolint:gosec // a time zone offset in seconds
		}).Export("formulon_host_utc_offset").Instantiate(ctx)
	return err
}

func call(ctx context.Context, in *wasmpool.Instance, fn string, args ...uint64) ([]byte, error) {
	res, err := in.Func(fn).Call(ctx, args...)
	if err != nil {
		return nil, err
	}
	p, err := in.Func("fx_result").Call(ctx)
	if err != nil {
		return nil, err
	}
	n, err := in.Func("fx_result_len").Call(ctx)
	if err != nil {
		return nil, err
	}
	out, err := in.Read(wasmpool.Buf{P: uint32(p[0]), N: uint32(n[0])}, uint32(n[0])) //nolint:gosec // a wasm32 pointer and length
	if err != nil {
		return nil, err
	}
	if status := int32(res[0]); status != 0 { //nolint:gosec // the glue returns an i32
		r := reader{b: out}
		r.u32()
		msg := r.str()
		if status == 1 {
			return nil, fmt.Errorf("%w: %s", ErrLoad, msg)
		}
		return nil, fmt.Errorf("%w: %s", ErrApply, msg)
	}
	return out, nil
}

// Calc returns ctx's error as soon as ctx ends; Formulon then finishes in the background, so res is read only when
// With returned after the call (https://github.com/ZhijieGears/gearkit/blob/go/v0.9.0/README.md, section
// WebAssembly).
func (e *Engine) Calc(ctx context.Context, q *Request) (*Result, error) {
	req := encode(q)
	var res *Result
	err := e.pool.With(ctx, func(err error) bool { return errors.Is(err, ErrLoad) || errors.Is(err, ErrApply) },
		func(in *wasmpool.Instance) error {
			d, err := in.Put(ctx, req, 0)
			if err != nil {
				return err
			}
			defer in.Release(ctx, d)
			b, err := call(ctx, in, "fx_calc", uint64(d.P), uint64(len(req)))
			if err != nil {
				return err
			}
			if res, err = decode(b); err != nil {
				return err
			}
			if in.Mod.Memory().Size() > maxKeptMemory {
				return errDrop
			}
			return nil
		})
	if err != nil && !errors.Is(err, errDrop) {
		return nil, err
	}
	return res, nil
}

func encode(q *Request) []byte {
	var w writer
	var flags uint32
	if q.HasFile {
		flags |= 1
	}
	if q.Date1904 != nil {
		flags |= 2
		if *q.Date1904 {
			flags |= 4
		}
	}
	if q.SetIteration {
		flags |= 8
		if q.Iteration {
			flags |= 16
		}
	}
	if q.ReturnFile {
		flags |= 32
	}
	w.u32(flags)
	w.f64(q.MaxChange)
	w.u32(q.MaxCount)
	w.str(q.Profile)
	w.bytes(q.File)
	w.u32(uint32(len(q.Sheets))) //nolint:gosec // within the contract's maxItems
	for _, s := range q.Sheets {
		w.str(s.Name)
	}
	w.u32(uint32(len(q.Names))) //nolint:gosec // within the contract's maxItems
	for _, n := range q.Names {
		w.str(n.Name)
		w.str(n.Sheet)
		w.str(n.Value)
	}
	for _, s := range q.Sheets {
		w.u32(uint32(len(s.Cells))) //nolint:gosec // within the contract's maxItems
		for _, c := range s.Cells {
			w.u32(c.Row)
			w.u32(c.Col)
			w.b = append(w.b, c.Kind)
			switch c.Kind {
			case Number:
				w.f64(c.Num)
			case String, Error, Formula:
				w.str(c.Text)
			case Boolean:
				if c.Bool {
					w.b = append(w.b, 1)
				} else {
					w.b = append(w.b, 0)
				}
			case Array:
				w.str(c.Text)
				w.u32(c.LastRow)
				w.u32(c.LastCol)
			}
		}
	}
	return w.b
}

func decode(b []byte) (*Result, error) {
	r := reader{b: b}
	r.u32()
	res := &Result{Date1904: r.u8() != 0}
	sheets := r.u32()
	for range sheets {
		if r.err != nil {
			break
		}
		s := ResultSheet{Name: r.str()}
		n := r.u32()
		if r.err == nil && uint64(n)*13 <= uint64(len(r.b)) {
			s.Cells = make([]ResultCell, 0, n)
		}
		for range n {
			if r.err != nil {
				break
			}
			c := ResultCell{Row: r.u32(), Col: r.u32(), Type: r.u8()}
			switch c.Type {
			case Number:
				c.Num = r.f64()
			case String, Error:
				c.Text = r.str()
			case Boolean:
				c.Bool = r.u8() != 0
			}
			c.Formula = r.str()
			if r.u8() != 0 {
				c.Spill = &Spill{FirstRow: r.u32(), FirstCol: r.u32(), LastRow: r.u32(), LastCol: r.u32()}
			}
			s.Cells = append(s.Cells, c)
		}
		res.Sheets = append(res.Sheets, s)
	}
	for range r.u32() {
		if r.err != nil {
			break
		}
		res.Circular = append(res.Circular, Ref{Sheet: r.u32(), Row: r.u32(), Col: r.u32()})
	}
	for range r.u32() {
		if r.err != nil {
			break
		}
		res.Names = append(res.Names, r.str())
	}
	if f := r.bytes(); len(f) > 0 {
		res.File = f
	}
	if r.err != nil {
		return nil, r.err
	}
	return res, nil
}

type writer struct{ b []byte }

func (w *writer) u32(v uint32)  { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *writer) f64(v float64) { w.b = binary.LittleEndian.AppendUint64(w.b, math.Float64bits(v)) }
func (w *writer) str(s string) {
	w.u32(uint32(len(s))) //nolint:gosec // strings within the contract's maxLength
	w.b = append(w.b, s...)
}

func (w *writer) bytes(b []byte) {
	w.u32(uint32(len(b))) //nolint:gosec // files within the file_bytes limit
	w.b = append(w.b, b...)
}

var errShort = errors.New("formulon.wasm returned a truncated result")

type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil || n > len(r.b) {
		r.err = errShort
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) u32() uint32 {
	if v := r.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (r *reader) u8() uint8 {
	if v := r.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (r *reader) f64() float64 {
	if v := r.take(8); v != nil {
		return math.Float64frombits(binary.LittleEndian.Uint64(v))
	}
	return 0
}

func (r *reader) str() string { return string(r.bytes()) }

func (r *reader) bytes() []byte {
	n := r.u32()
	if r.err != nil {
		return nil
	}
	return r.take(int(n))
}
