// api.go — merval --api: próximos trenes reales consultando directamente el
// RPC público ms4 de Metro Valparaíso (el mismo que usa la app EFE, sin
// autenticación; ingeniería inversa en efe.md), con caché local de 30 s igual
// al puente web (merval.php): consultas repetidas dentro de la ventana no
// salen a la red.
//
// Uso:
//
//	merval --api sol                         ambas direcciones, tiempo real
//	merval --api --from elsol --to limache   un tramo: filtra los trenes que
//	                                         alcanzan el destino y estima la
//	                                         llegada con el modelo local
//
// El RPC responde «N minutos» relativos al momento de la consulta: la hora
// estimada se calcula contra el instante real de la consulta (o del caché, si
// aplicó), no contra la hora de ejecución.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// TTL dinámico del caché local: EFE emite «N minutos» con N mínimo = 2 (su
	// granularidad real), así que los valores estables no cambian por ~2 min.
	// Pero «cercano» = tren partiendo: ese dato es efímero y merece caché corta.
	realCacheTTL        = 120 * time.Second // respuestas sin «cercano» (valores estables)
	realCacheTTLCercano = 45 * time.Second  // respuestas con «cercano» (tren inminente)
	// args de la app (ver sync.go): idDestino=1 hacia Puerto, 20 hacia Limache
	realDestinoPuerto  = 1
	realDestinoLimache = 20
)

var realHTTP = &http.Client{Timeout: 15 * time.Second}

// ---------- caché de 30 s (directorio de caché del usuario) ----------

func realCachePath(o, d int) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "merval", fmt.Sprintf("ms4-%d-%d.json", o, d))
}

// realCacheLeer devuelve el cuerpo en caché y el instante de esa consulta
// (mtime del archivo): los «N minutos» de EFE son relativos a él.
// El TTL es dinámico: 45 s si el cuerpo contiene «cercano» (tren partiendo),
// 120 s si no (valores «N minutos» estables — EFE no actualiza más rápido).
func realCacheLeer(o, d int) ([]byte, time.Time, bool) {
	p := realCachePath(o, d)
	fi, err := os.Stat(p)
	if err != nil {
		return nil, time.Time{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, time.Time{}, false
	}
	ttl := realCacheTTL
	if bytes.Contains(raw, []byte(`"cercano"`)) {
		ttl = realCacheTTLCercano
	}
	if time.Since(fi.ModTime()) > ttl {
		return nil, time.Time{}, false
	}
	return raw, fi.ModTime(), true
}

func realCacheGuardar(o, d int, raw []byte) {
	p := realCachePath(o, d)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return
	}
	_ = os.WriteFile(p, raw, 0644) // mtime = instante de la consulta
}

// ---------- consulta al RPC público ----------

// idMS4 mapea el apiId de merval.json (1-21) al idOrigen del RPC ms4 de EFE
// (1-20; 20=Limache, 19≈Peñablanca). Un idOrigen=21 siempre devuelve COD-100.
func idMS4(apiID int) int {
	if apiID >= 20 {
		return apiID - 1
	}
	return apiID
}

// idDestinoMS4 normaliza la dirección a 1 (hacia Puerto) o 20 (hacia Limache;
// EFE acepta 21 como equivalente a 20).
func idDestinoMS4(dest int) int {
	if dest >= 20 {
		return 20
	}
	return 1
}

// realMS4 consulta un par origen/destino (caché de 30 s primero, como la web).
// Devuelve la respuesta, el instante de referencia de sus tiempos y si salió
// del caché.
func realMS4(o, d int) (respMS4, time.Time, bool, error) {
	o, d = idMS4(o), idDestinoMS4(d)
	if raw, ref, ok := realCacheLeer(o, d); ok {
		var r respMS4
		if json.Unmarshal(raw, &r) == nil && r.Status == "OK" {
			return r, ref, true, nil
		}
	}
	arg := url.QueryEscape(fmt.Sprintf(`{"idOrigen":%d,"idDestino":%d}`, o, d))
	req, err := http.NewRequest("GET", efeMS4Base+arg, nil)
	if err != nil {
		return respMS4{}, time.Time{}, false, err
	}
	req.Header.Set("User-Agent", efeUserAgent) // UA de la app, como --sync
	req.Header.Set("Accept", "application/json")
	resp, err := realHTTP.Do(req)
	if err != nil {
		return respMS4{}, time.Time{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return respMS4{}, time.Time{}, false, fmt.Errorf("HTTP %d desde ms4", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return respMS4{}, time.Time{}, false, err
	}
	var r respMS4
	if err := json.Unmarshal(raw, &r); err != nil {
		// ms4 devuelve errores con "status": 2 (número, no "OK"): extraer el
		// mensaje del servidor para no enmascararlo con "respuesta inesperada"
		var errResp struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &errResp) == nil && errResp.Message != "" {
			return respMS4{}, time.Time{}, false, fmt.Errorf("ms4: %s", errResp.Message)
		}
		return respMS4{}, time.Time{}, false, fmt.Errorf("respuesta inesperada de ms4")
	}
	if r.Status != "OK" {
		return respMS4{}, time.Time{}, false, fmt.Errorf("ms4: %s", r.Message.ServiceState.WarningMessage)
	}
	ref := time.Now()
	realCacheGuardar(o, d, raw)
	return r, ref, false, nil
}

// ---------- modelos de salida ----------

var reRealMinutos = regexp.MustCompile(`^(\d+)\s+minutos?$`)

func realMinutos(tiempo string) (int, bool) {
	m := reRealMinutos.FindStringSubmatch(strings.TrimSpace(tiempo))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// realEtiqueta traduce «cercano» a un mensaje con urgencia: el tren está
// llegando a la estación (menos de ~2 min — la escala numérica de EFE parte
// en «2 minutos»; hallazgo documentado en efe.md). Otros textos desconocidos
// se muestran tal cual, sin inventar.
func realEtiqueta(tiempo string) (etiqueta, detalle string, ok bool) {
	if strings.EqualFold(strings.TrimSpace(tiempo), "cercano") {
		return "¡Llegando!", "menos de 2 min", true
	}
	return "", "", false
}

// terminalDeHasta resuelve «Hasta Puerto» → Station (para saber si un tren
// alcanza el destino del tramo).
func terminalDeHasta(d *Data, hasta string) (Station, bool) {
	nombre := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(hasta), "hasta "))
	for i := range d.Estaciones {
		if strings.ToLower(d.Estaciones[i].Nombre) == nombre {
			return d.Estaciones[i], true
		}
	}
	return Station{}, false
}

// SalidaReal es un servicio informado por EFE para una dirección.
type SalidaReal struct {
	Tiempo          string `json:"tiempo"`                    // texto EFE: «14 minutos» | «cercano»
	Minutos         int    `json:"minutos,omitempty"`         // parseado (0 = sin hora exacta)
	SalidaEstimada  string `json:"salida_estimada,omitempty"` // HH:MM, relativo al instante de la consulta
	Hasta           string `json:"hasta"`                     // «Hasta Puerto»
	IDServicio      string `json:"idServicio,omitempty"`
	LlegaDestino    *bool  `json:"llega_a_destino,omitempty"`  // con --to
	LlegadaEstimada string `json:"llegada_estimada,omitempty"` // con --to: modelo local de viaje
}

// DireccionReal agrupa los servicios de una dirección (hacia un terminal).
type DireccionReal struct {
	Hacia     string       `json:"hacia"`    // hacia_puerto | hacia_limache
	Terminal  string       `json:"terminal"` // Puerto | Limache
	Servicios []SalidaReal `json:"servicios"`
	Aviso     string       `json:"aviso,omitempty"` // warningMessage de EFE si no hay servicios
}

// ResultReal es la respuesta completa de --real.
type ResultReal struct {
	Linea         string          `json:"linea"`
	Estacion      string          `json:"estacion"`
	Destino       string          `json:"destino,omitempty"` // con --to
	FechaConsulta string          `json:"fecha_consulta"`
	Fuente        string          `json:"fuente"`
	Cache         bool            `json:"cache"` // alguna consulta salió del caché local
	Direcciones   []DireccionReal `json:"direcciones"`
	Notas         []string        `json:"notas"`
}

// ---------- ejecución ----------

// runReal consulta el RPC por estación (ambas direcciones) o por tramo (--to:
// se filtran los trenes que no alcanzan el destino y se estima la llegada con
// el modelo local de viaje, como el planificador del panel).
func runReal(d *Data, st, stTo Station, asJSON bool, md markdownFlag) {
	tipo := []struct {
		dirKey  string
		termAPI int
		destino int
	}{}
	if stTo.APIID != 0 {
		if stTo.APIID > st.APIID {
			tipo = append(tipo, struct {
				dirKey  string
				termAPI int
				destino int
			}{"hacia_limache", 21, realDestinoLimache})
		} else {
			tipo = append(tipo, struct {
				dirKey  string
				termAPI int
				destino int
			}{"hacia_puerto", 1, realDestinoPuerto})
		}
	} else {
		if st.APIID != 1 {
			tipo = append(tipo, struct {
				dirKey  string
				termAPI int
				destino int
			}{"hacia_puerto", 1, realDestinoPuerto})
		}
		if st.APIID != 21 {
			tipo = append(tipo, struct {
				dirKey  string
				termAPI int
				destino int
			}{"hacia_limache", 21, realDestinoLimache})
		}
	}

	res := ResultReal{
		Linea:         d.Linea.Nombre,
		Estacion:      st.Nombre,
		Destino:       stTo.Nombre,
		FechaConsulta: time.Now().Format("2006-01-02 15:04"),
		Fuente:        "ms4.metrovalparaiso.cl (RPC público EFE, sin auth) · caché local dinámica (45/120 s)",
	}
	for _, t := range tipo {
		term, _ := d.resolveAPIID(t.termAPI)
		r, ref, cache, err := realMS4(st.APIID, t.destino)
		if err != nil {
			fail("no se pudo consultar ms4 (%s → %s): %v", st.Nombre, term.Nombre, err)
		}
		res.Cache = res.Cache || cache
		refMin := ref.Hour()*60 + ref.Minute()
		viaje := 0
		if stTo.APIID != 0 {
			viaje = d.viajeMinutos(st, stTo)
		}
		dir := DireccionReal{Hacia: t.dirKey, Terminal: term.Nombre}
		if len(r.Object.Servicios) == 0 {
			dir.Aviso = r.Message.ServiceState.WarningMessage
		}
		for _, s := range r.Object.Servicios {
			sal := SalidaReal{Tiempo: s.Tiempo, Hasta: s.Hasta, IDServicio: s.IDServicio}
			if m, ok := realMinutos(s.Tiempo); ok {
				sal.Minutos = m
				sal.SalidaEstimada = fmtMin(refMin + m)
			}
			if stTo.APIID != 0 {
				cubre := true
				if termHasta, ok := terminalDeHasta(d, s.Hasta); ok {
					if stTo.APIID > st.APIID {
						cubre = termHasta.APIID >= stTo.APIID
					} else {
						cubre = termHasta.APIID <= stTo.APIID
					}
				}
				sal.LlegaDestino = &cubre
				if cubre && sal.Minutos > 0 {
					sal.LlegadaEstimada = fmtMin(refMin + sal.Minutos + viaje)
				}
			}
			dir.Servicios = append(dir.Servicios, sal)
		}
		res.Direcciones = append(res.Direcciones, dir)
	}
	res.Notas = append(res.Notas,
		"«cercano» (texto crudo de EFE, conservado en JSON) = tren llegando a la estación: la escala de EFE parte en «2 minutos»",
		"«N minutos» relativos al instante de la consulta (caché ≤ 30 s); llegada estimada con el modelo local de viaje",
		"EFE no documenta esta API para terceros: una lista vacía no garantiza que no haya trenes")

	emitReal(res, md, asJSON, "merval-api-"+st.Slug+".md")
}

// resolveAPIID resuelve una estación por apiId (helper de runReal).
func (d *Data) resolveAPIID(apiID int) (Station, bool) {
	for _, s := range d.Estaciones {
		if s.APIID == apiID {
			return s, true
		}
	}
	return Station{}, false
}

// ---------- presentación ----------

func renderRealPretty(r ResultReal) {
	const w = 58
	fmt.Println(paint(ansiCyan+ansiBold, "🚆 "+r.Linea))
	fmt.Println(line(w))
	estado := paint(ansiGreen, "🟢 tiempo real EFE")
	if r.Cache {
		estado = paint(ansiYellow, "💾 caché local (≤ "+realTTLDesc(r)+")")
	}
	fmt.Printf("  %s · %s\n", paint(ansiBold+ansiWhite, "Estación: "+r.Estacion), estado)
	if r.Destino != "" {
		fmt.Printf("  → %s\n", paint(ansiBold+ansiWhite, r.Destino))
	}
	fmt.Printf("  %s\n", paint(ansiDim, r.FechaConsulta))
	for _, dir := range r.Direcciones {
		flecha, titulo := "⬇️", "HACIA PUERTO"
		if dir.Hacia == "hacia_limache" {
			flecha, titulo = "⬆️", "HACIA LIMACHE"
		}
		fmt.Println()
		fmt.Printf("  %s\n", paint(ansiBold+ansiYellow, flecha+"   "+titulo))
		if len(dir.Servicios) == 0 {
			nota := "sin servicios informados"
			if dir.Aviso != "" {
				nota += " · " + dir.Aviso
			}
			fmt.Printf("   %s\n", paint(ansiYellow, "⚠ "+nota))
			continue
		}
		for _, s := range dir.Servicios {
			hora, falta := s.SalidaEstimada, ""
			if s.Minutos > 0 {
				falta = " (" + enTexto(s.Minutos) + ")"
			}
			if et, det, ok := realEtiqueta(s.Tiempo); ok {
				if hora == "" {
					hora = et
				}
				falta = " (" + det + ")"
			} else if hora == "" {
				hora = s.Tiempo
			}
			switch {
			case s.LlegaDestino != nil && !*s.LlegaDestino:
				fmt.Printf("   %s%s %s\n", paint(ansiWhite, hora), paint(ansiDim, falta),
					paint(ansiYellow, "⚠ "+strings.TrimPrefix(s.Hasta, "Hasta ")+" — no llega a "+r.Destino))
			case s.LlegadaEstimada != "":
				fmt.Printf("   %s%s %s\n", paint(ansiGreen+ansiBold, hora), paint(ansiYellow, falta),
					paint(ansiGreen, "→ llega "+r.Destino+" ~"+s.LlegadaEstimada))
			default:
				fmt.Printf("   %s%s %s\n", paint(ansiGreen+ansiBold, hora), paint(ansiYellow, falta),
					paint(ansiDim, "→ "+strings.TrimPrefix(s.Hasta, "Hasta ")))
			}
		}
	}
	fmt.Println()
	for _, n := range r.Notas {
		fmt.Printf("  %s\n", paint(ansiDim, "· "+n))
	}
	fmt.Println(line(w))
}

func renderRealMarkdown(r ResultReal) string {
	var b strings.Builder
	b.WriteString("# 🚆 " + r.Linea + " · tiempo real EFE\n\n")
	b.WriteString(fmt.Sprintf("**Estación: %s**", r.Estacion))
	if r.Destino != "" {
		b.WriteString(" → **" + r.Destino + "**")
	}
	b.WriteString("\n\n" + r.FechaConsulta + " · " + r.Fuente + "\n\n")
	for _, dir := range r.Direcciones {
		b.WriteString("## " + strings.ToUpper(strings.ReplaceAll(dir.Hacia, "_", " ")) + "\n\n")
		if len(dir.Servicios) == 0 {
			b.WriteString("Sin servicios informados" + avisoMD(dir.Aviso) + ".\n\n")
			continue
		}
		b.WriteString("| salida | falta | hasta | llega |\n|---:|---:|---|---:|\n")
		for _, s := range dir.Servicios {
			hora, falta, hasta := s.SalidaEstimada, s.Tiempo, strings.TrimPrefix(s.Hasta, "Hasta ")
			if et, det, ok := realEtiqueta(s.Tiempo); ok {
				if hora == "" {
					hora = et
				}
				falta = det
			} else if hora == "" {
				hora = "—"
			}
			llega := "—"
			switch {
			case s.LlegaDestino != nil && !*s.LlegaDestino:
				llega = "⚠ no llega a " + r.Destino
			case s.LlegadaEstimada != "":
				llega = "~" + s.LlegadaEstimada
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", hora, falta, hasta, llega))
		}
		b.WriteString("\n")
	}
	b.WriteString("## Notas\n\n")
	for _, n := range r.Notas {
		b.WriteString("- " + n + "\n")
	}
	return b.String()
}

func avisoMD(aviso string) string {
	if aviso == "" {
		return ""
	}
	return " (" + aviso + ")"
}

// realTTLDesc describe el TTL de caché aplicable a la respuesta (para el
// indicador 💾 del CLI): 45 s si hay «cercano», 120 s si no.
func realTTLDesc(r ResultReal) string {
	for _, dir := range r.Direcciones {
		for _, s := range dir.Servicios {
			if strings.EqualFold(s.Tiempo, "cercano") {
				return "45 s"
			}
		}
	}
	return "120 s"
}

// emitReal decide la presentación de --api (pretty / JSON / Markdown).
func emitReal(r ResultReal, md markdownFlag, asJSON bool, defaultName string) {
	switch {
	case asJSON && md.set:
		fail("--json y --markdown son excluyentes")
	case asJSON:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(r)
	case md.set:
		path := md.path
		if path == "" {
			path = defaultName
		}
		writeMarkdown(renderRealMarkdown(r), path)
	default:
		renderRealPretty(r)
	}
}
