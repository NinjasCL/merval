package main

import "testing"

// TestRealEtiqueta: «cercano» (el piso de la escala de EFE, que parte en
// «2 minutos») se traduce a un mensaje con urgencia; el resto va tal cual.
func TestRealEtiqueta(t *testing.T) {
	for _, c := range []struct {
		in, sal, det string
		ok           bool
	}{
		{"cercano", "¡Llegando!", "menos de 2 min", true},
		{"Cercano", "¡Llegando!", "menos de 2 min", true},
		{"  cercano  ", "¡Llegando!", "menos de 2 min", true},
		{"14 minutos", "", "", false},
		{"otra cosa", "", "", false},
		{"", "", "", false},
	} {
		sal, det, ok := realEtiqueta(c.in)
		if ok != c.ok || sal != c.sal || det != c.det {
			t.Fatalf("realEtiqueta(%q) = (%q, %q, %v); want (%q, %q, %v)",
				c.in, sal, det, ok, c.sal, c.det, c.ok)
		}
	}
}
