package main

import (
	"github.com/ZhijieGears/formula/bench/adapt/formulonwasm"
	"github.com/ZhijieGears/formula/bench/footprint/measure"
)

func main() { measure.Run("重算", formulonwasm.Prepare, formulonwasm.Run) }
