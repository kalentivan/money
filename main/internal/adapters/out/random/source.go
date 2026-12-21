// Package random содержит источник случайности для доменных сценариев промокодов.
package random

import (
	"math/rand"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

var _ model.RandomGenerator = Source{}

// Source реализует model.RandomGenerator через математический генератор stdlib.
// Верхнеуровневые функции math/rand безопасны для конкурентного использования.
type Source struct{}

// Intn возвращает случайное число в диапазоне [0, n).
func (Source) Intn(n int) int { return rand.Intn(n) }

// Float64 возвращает случайное число в диапазоне [0.0, 1.0).
func (Source) Float64() float64 { return rand.Float64() }
