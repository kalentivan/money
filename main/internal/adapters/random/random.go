package random

import "math/rand"

type Generator struct{}

func (Generator) Intn(n int) int   { return rand.Intn(n) }
func (Generator) Float64() float64 { return rand.Float64() }
