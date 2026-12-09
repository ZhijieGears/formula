package formula

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"

	gearkit "github.com/ZhijieGears/gearkit/go"
	"github.com/ZhijieGears/gearkit/go/datapack"

	"github.com/ZhijieGears/formula/engine"
	"github.com/ZhijieGears/formula/gen"
)

//go:embed gear.yaml
var Manifest []byte

type Gear struct {
	limits Limits
	engine func() (calc, error)
}

// calc is the engine, or why it is missing: a raw file not installed fails the requests that need it, not the start
// (gearkit v0.6.0 datapack.ErrMissing).
type calc struct {
	e       *engine.Engine
	missing error
}

var _ gen.Handler = (*Gear)(nil)

// New builds the Gear on the data installed in dataDir. Everything it builds from code or data is a load unit
// registered in the returned Units (launchpad docs/platform/performance.md section 2): data packages, raw files
// and the models of c.Models through Units.Data, the rest through gearkit.Unit; nothing is built at package
// initialization.
func New(dataDir string, c gearkit.Config) (*Gear, *gearkit.Units, error) {
	units := gearkit.NewUnits(c)
	data, err := units.Data(dataDir, Manifest)
	if err != nil {
		return nil, nil, err
	}
	l, err := limitsOf(c)
	if err != nil {
		return nil, nil, err
	}
	g := &Gear{limits: l, engine: gearkit.Unit(units, "formulon", func() (calc, error) {
		b, err := data.File("formulon")
		if errors.Is(err, datapack.ErrMissing) {
			return calc{missing: err}, nil
		}
		if err != nil {
			return calc{}, err
		}
		e, err := engine.New(b, runtime.GOMAXPROCS(0))
		return calc{e: e}, err
	})}
	if err := units.Start(); err != nil {
		return nil, nil, err
	}
	return g, units, nil
}

func limitsOf(c gearkit.Config) (Limits, error) {
	l := DefaultLimits()
	if len(c.Raw) == 0 {
		return l, nil
	}
	var raw struct {
		Limits *Limits `json:"limits"`
	}
	raw.Limits = &l
	if err := json.Unmarshal(c.Raw, &raw); err != nil {
		return l, fmt.Errorf("config: %w", err)
	}
	switch {
	case l.FileBytes < 1 || l.FileBytes > 100<<20:
		return l, errors.New("config: limits.file_bytes must be 1 to 104857600")
	case l.UnpackedBytes < 1 || l.UnpackedBytes > 4<<30:
		return l, errors.New("config: limits.unpacked_bytes must be 1 to 4294967296")
	case l.Parts < 1 || l.Parts > 100000:
		return l, errors.New("config: limits.parts must be 1 to 100000")
	case l.Ratio < 1 || l.Ratio > 1100:
		return l, errors.New("config: limits.ratio must be 1 to 1100")
	}
	return l, nil
}

func Open(dataDir string, c gearkit.Config) (http.Handler, error) {
	g, _, err := New(dataDir, c)
	if err != nil {
		return nil, err
	}
	return Handler(g)
}

func Handler(g *Gear) (http.Handler, error) {
	return gen.NewServer(g,
		gen.WithErrorHandler(gearkit.ErrorHandler),
		gen.WithNotFound(gearkit.NotFound),
		gen.WithMethodNotAllowed(gearkit.MethodNotAllowed),
	)
}

func (g *Gear) NewError(ctx context.Context, err error) *gen.ProblemStatusCode {
	var p gearkit.Problem
	if re := (*RequestError)(nil); errors.As(err, &re) {
		p = gearkit.Problem{Status: http.StatusBadRequest, Code: gearkit.CodeInvalidRequest, Detail: re.Detail}
	} else {
		p = gearkit.ProblemFor(ctx, err)
	}
	return &gen.ProblemStatusCode{StatusCode: p.Status, Response: gen.Problem{
		Type: "about:blank", Status: p.Status, Code: p.Code, Retryable: p.Retryable, Detail: gen.NewOptString(p.Detail),
	}}
}
