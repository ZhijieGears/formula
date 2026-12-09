// Package formulonwasm calculates with the Gear: Formulon v0.19.0 built for WebAssembly (formulon.wasm, the file
// gear.yaml lists), run by wazero through formula.Gear.Calculate.
package formulonwasm

import (
	"context"
	"encoding/json"
	"os"
	"sync"

	gearkit "github.com/ZhijieGears/gearkit/go"
	"github.com/ZhijieGears/gearkit/go/datapack"

	"github.com/ZhijieGears/formula"
	"github.com/ZhijieGears/formula/gen"
)

var gear = sync.OnceValues(func() (*formula.Gear, error) {
	dir, err := os.MkdirTemp("", "formulonwasm")
	if err != nil {
		return nil, err
	}
	if err := datapack.Install(dir, formula.Manifest); err != nil {
		return nil, err
	}
	g, _, err := formula.New(dir, gearkit.Config{})
	return g, err
})

type input struct {
	g   *formula.Gear
	req *gen.CalculateRequest
}

func Prepare(c map[string]any) any {
	g, err := gear()
	if err != nil {
		panic(err)
	}
	b, err := json.Marshal(c["workbook"])
	if err != nil {
		panic(err)
	}
	var w gen.Workbook
	if err := w.UnmarshalJSON(b); err != nil {
		panic(err)
	}
	return input{g: g, req: &gen.CalculateRequest{Workbooks: []gen.Workbook{w}}}
}

func Run(in any) any {
	x, _ := in.(input)
	res, err := x.g.Calculate(context.Background(), x.req)
	if err != nil {
		panic(err)
	}
	return &res.Results[0]
}
