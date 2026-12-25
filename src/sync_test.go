package main

// TestAplicarSyncPreservaEstaciones asegura que la escritura quirúrgica del
// --sync jamás toque las estaciones: GPS y kmDesdePuerto son data calibrada
// (nodos OSM exactos para Miramar/Hospital/Chorrillos/El Salto/Valencia;
// km recalibrados con rectas GPS × escala al total oficial de 43 km).
//
// El sync reemplaza SOLO franjasTarifarias, tarifas (append) y tiempoReal
// (splices por offsets); este test aplica un sync simulado completo sobre
// una copia del merval.json real y verifica que la sección estaciones
// quede byte a byte idéntica, con los valores corregidos intactos.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAplicarSyncPreservaEstaciones(t *testing.T) {
	raw, err := os.ReadFile("merval.json")
	if err != nil {
		t.Skip("merval.json no disponible junto al test:", err)
	}
	copia := filepath.Join(t.TempDir(), "merval.json")
	if err := os.WriteFile(copia, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// sección estaciones del original, para comparar byte a byte
	antesIni, antesFin, ok := findTopValue(string(raw), "estaciones")
	if !ok {
		t.Fatal("no se encontró la sección estaciones en merval.json")
	}
	estacionesAntes := string(raw)[antesIni:antesFin]

	// valores corregidos que deben sobrevivir a cualquier sync
	// (GPS = places de Google Maps, verificados contra nodos OSM 2026-12-25)
	claves := map[string][3]float64{ // slug: {lat, lng, km}
		"miramar":  {-33.0249638, -71.5615964, 8.08},
		"hospital": {-33.0285403, -71.543108, 10.17},
		"limache":  {-32.9842667, -71.277706, 43.0},
	}

	verificar := func(etapa string) {
		t.Helper()
		despues, err := os.ReadFile(copia)
		if err != nil {
			t.Fatal(etapa, ":", err)
		}
		// 1) la sección estaciones queda byte a byte idéntica
		ini, fin, ok := findTopValue(string(despues), "estaciones")
		if !ok {
			t.Fatal(etapa, ": sección estaciones desapareció tras el sync")
		}
		if string(despues)[ini:fin] != estacionesAntes {
			t.Fatal(etapa, ": el sync modificó la sección estaciones (debe preservarla byte a byte)")
		}
		// 2) los valores corregidos siguen exactos
		var d Data
		if err := json.Unmarshal(despues, &d); err != nil {
			t.Fatal(etapa, ": JSON inválido tras el sync:", err)
		}
		porSlug := map[string]Station{}
		for _, s := range d.Estaciones {
			porSlug[s.Slug] = s
		}
		for slug, want := range claves {
			s, ok := porSlug[slug]
			if !ok {
				t.Fatalf("%s: estación %q no está en el JSON", etapa, slug)
			}
			if s.Lat != want[0] || s.Lng != want[1] || s.KmDesdePuerto != want[2] {
				t.Fatalf("%s: %q cambió tras el sync: got (%v,%v,%v) want (%v,%v,%v)",
					etapa, slug, s.Lat, s.Lng, s.KmDesdePuerto, want[0], want[1], want[2])
			}
		}
	}

	// pass 1: sync completo — franjas cambiadas + tarifa nueva + tiempoReal
	franjas := []Franja{{Tipo: "punta", Desde: "06:30", Hasta: "09:00"}}
	nueva := Tarifa{Origen: "Puerto", Destino: "Limache", Tipo: "punta", Perfil: "normal", Pasajero: 1, CLP: 1390}
	tr := &tiempoRealJSON{
		Fecha:   "2026-12-25 09:00:00",
		TipoDia: "laboral",
		Fuente:  "test",
		Salidas: map[string]map[string][]servicioMS4{},
	}
	var antes []Tarifa
	{
		var d Data
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		antes = d.Tarifas
	}
	if _, err := aplicarSync(copia, franjas, true, []Tarifa{nueva}, tr); err != nil {
		t.Fatal("aplicarSync (completo):", err)
	}
	verificar("sync completo")
	{
		var d Data
		despues, _ := os.ReadFile(copia)
		if err := json.Unmarshal(despues, &d); err != nil {
			t.Fatal(err)
		}
		if len(d.Tarifas) != len(antes)+1 {
			t.Fatalf("tarifas: esperaba %d tras el append, hay %d", len(antes)+1, len(d.Tarifas))
		}
	}

	// pass 2: sync mínimo — solo tiempoReal (el caso más frecuente)
	if _, err := aplicarSync(copia, nil, false, nil, tr); err != nil {
		t.Fatal("aplicarSync (mínimo):", err)
	}
	verificar("sync mínimo")
}
