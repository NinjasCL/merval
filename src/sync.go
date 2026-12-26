package main

// --sync: actualiza merval.json consultando los mismos servicios en línea que
// la app "EFE Trenes de Chile" (v1.26.7), descubiertos vía mitmproxy:
//
//	POST apiefe-v2.ncas.app/api/v2/getBlockScheduleService?serviceId=7 → franjas punta/fuera
//	POST apiefe-v2.ncas.app/api/v2/getStations?serviceId=7            → estaciones (verificación)
//	GET  ms4.metrovalparaiso.cl/?arg={"idOrigen":N,"idDestino":M}     → próximos trenes por estación/dirección
//	POST apiefe-v2.ncas.app/api/v2/calculateTariff                   → tarifa por tramo × perfil × franja
//
// Cortesía con los servidores: pausa entre consultas (--sync-delay, 400 ms
// por defecto, mínimo 200), reintentos con backoff, tope de fallos
// consecutivos, y matriz de tarifas deduplicada por ZONAS (la tarifa EFE es
// por zonas, no por tramo: un par representativo + un par de control por
// combinación × perfil × franja cubre los 420 tramos vía fórmula validada).
// --sync-full barre todos los tramos si se quiere la captura literal.
//
// Autenticación (x-api-key + authorization + gtoken, el mismo handshake que
// la app): archivo efe-auth.json junto a merval.json (NO se versiona) o
// variables de entorno MERVAL_EFE_XAPIKEY / MERVAL_EFE_AUTH / MERVAL_EFE_GTOKEN.
// ms4 no requiere autenticación. Todas las consultas usan el User-Agent de
// la propia app (okhttp/4.9.2) para simular el cliente oficial.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	efeAPIBase    = "https://apiefe-v2.ncas.app/api/v2/"
	efeMS4Base    = "https://ms4.metrovalparaiso.cl/?arg="
	efeUserAgent  = "okhttp/4.9.2" // el UA de la app EFE Trenes de Chile v1.26.7
	efeRetrasoMin = 200            // ms mínimos entre consultas
	efeFallosMax  = 4              // fallos consecutivos antes de abortar
)

// ---------- credenciales ----------

type EFEAuth struct {
	XApiKey       string `json:"xApiKey"`
	Authorization string `json:"authorization"`
	Gtoken        string `json:"gtoken"`
}

// loadEFEAuth resuelve credenciales: env MERVAL_EFE_* > efe-auth.json junto al
// archivo de datos. ms4 no las necesita; apiefe-v2 sí.
func loadEFEAuth(dataPath string) (EFEAuth, error) {
	a := EFEAuth{
		XApiKey:       os.Getenv("MERVAL_EFE_XAPIKEY"),
		Authorization: os.Getenv("MERVAL_EFE_AUTH"),
		Gtoken:        os.Getenv("MERVAL_EFE_GTOKEN"),
	}
	if raw, err := os.ReadFile(filepath.Join(filepath.Dir(dataPath), "efe-auth.json")); err == nil {
		var f EFEAuth
		if json.Unmarshal(raw, &f) == nil {
			if a.XApiKey == "" {
				a.XApiKey = f.XApiKey
			}
			if a.Authorization == "" {
				a.Authorization = f.Authorization
			}
			if a.Gtoken == "" {
				a.Gtoken = f.Gtoken
			}
		}
	}
	if a.XApiKey == "" || a.Authorization == "" || a.Gtoken == "" {
		return a, errors.New("faltan credenciales EFE: crear efe-auth.json junto a merval.json con {\"xApiKey\", \"authorization\", \"gtoken\"} (extraídas de los HAR; ver efe.md) o definir MERVAL_EFE_XAPIKEY / MERVAL_EFE_AUTH / MERVAL_EFE_GTOKEN")
	}
	return a, nil
}

// ---------- cliente con cortesía ----------

type syncClient struct {
	hc      *http.Client
	auth    EFEAuth
	delay   time.Duration
	total   int
	fails   int
	errores []string
	aborted bool
}

func newSyncClient(auth EFEAuth, delayMs int) *syncClient {
	if delayMs < efeRetrasoMin {
		delayMs = efeRetrasoMin
	}
	return &syncClient{
		hc:    &http.Client{Timeout: 12 * time.Second},
		auth:  auth,
		delay: time.Duration(delayMs) * time.Millisecond,
	}
}

// do ejecuta un request con retraso previo, UA de la app, reintentos con
// backoff y tope de fallos consecutivos. api=true agrega los headers de
// autenticación de apiefe-v2.
func (c *syncClient) do(method, rawURL string, body io.Reader, api bool) ([]byte, error) {
	if c.aborted {
		return nil, errors.New("sync abortado por fallos consecutivos")
	}
	var ultimoErr error
	for intento := 1; intento <= 3; intento++ {
		if intento > 1 {
			time.Sleep(c.delay * time.Duration(intento)) // backoff
		} else {
			time.Sleep(c.delay)
		}
		req, err := http.NewRequest(method, rawURL, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", efeUserAgent)
		if api {
			req.Header.Set("x-api-key", c.auth.XApiKey)
			req.Header.Set("Authorization", c.auth.Authorization)
			req.Header.Set("gtoken", c.auth.Gtoken)
			if body != nil {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
		}
		resp, err := c.hc.Do(req)
		if err != nil {
			ultimoErr = err
			continue // red/timeouts → reintentar
		}
		raw, rerr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			ultimoErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode >= 400 {
			c.fails++
			if c.fails >= efeFallosMax {
				c.aborted = true
			}
			return nil, fmt.Errorf("%s → HTTP %d: %s", rawURL, resp.StatusCode, truncar(string(raw), 200))
		}
		if rerr != nil {
			ultimoErr = rerr
			continue
		}
		c.total++
		c.fails = 0
		return raw, nil
	}
	c.fails++
	if c.fails >= efeFallosMax {
		c.aborted = true
		return nil, fmt.Errorf("abandonado tras reintentos: %v", ultimoErr)
	}
	return nil, ultimoErr
}

func truncar(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ---------- respuestas EFE ----------

type servicioMS4 struct {
	Hasta      string `json:"hasta"`
	Tipo       string `json:"tipo"`
	Tiempo     string `json:"tiempo"`
	IDServicio string `json:"idServicio"`
}

type respMS4 struct {
	Status  string `json:"status"`
	Message struct {
		ServiceState struct {
			IsActive       int    `json:"isActive"`
			WarningMessage string `json:"warningMessage"`
		} `json:"serviceState"`
		Operability struct {
			Via1 string `json:"via1"`
			Via2 string `json:"via2"`
			Day  string `json:"day"`
		} `json:"operability"`
	} `json:"message"`
	Object struct {
		Servicios []servicioMS4 `json:"servicios"`
	} `json:"object"`
}

type respCalculateTariff struct {
	Ok   bool `json:"ok"`
	Data []struct {
		Price  string `json:"price"`
		Status int    `json:"status"`
	} `json:"data"`
}

type respBlockSchedule struct {
	Ok   bool `json:"ok"`
	Data []struct {
		RateID    int    `json:"rateId"`
		RateName  string `json:"rateName"`
		HourStart string `json:"hourStart"`
		HourEnd   string `json:"hourEnd"`
	} `json:"data"`
}

type respGetStations struct {
	Ok   bool `json:"ok"`
	Data []struct {
		StationID   int     `json:"stationId"`
		StationName string  `json:"stationName"`
		ApiID       int     `json:"apiId"`
		Latitude    float64 `json:"latitude"`
		Longitude   float64 `json:"longitude"`
	} `json:"data"`
}

// tiempoRealJSON es la sección nueva de merval.json: instantánea de los
// próximos trenes reales por estación y dirección, tal como los reporta ms4.
type tiempoRealJSON struct {
	Fecha        string `json:"fecha"`
	TipoDia      string `json:"tipoDia"`
	Fuente       string `json:"fuente"`
	Operatividad struct {
		Activo int    `json:"activo"`
		Aviso  string `json:"aviso,omitempty"`
		Via1   string `json:"via1"`
		Via2   string `json:"via2"`
		Dia    string `json:"dia"`
	} `json:"operatividad"`
	Salidas map[string]map[string][]servicioMS4 `json:"salidas"`
}

// ---------- plan de tarifas ----------

type planTarifa struct {
	From       Station
	To         Station
	Perfil     Perfil
	Tipo       string // punta | fuera_de_punta
	TypeTariff int    // 12 punta | 13 fuera (ids EFE confirmados en capturas)
}

// pares por combinación de zonas: un representante + un par de control.
// El par de control valida que la tarifa siga siendo por zonas.
// OJO: Peñablanca pertenece a la zona B y C es solo Limache.
var combosZonas = []struct {
	zonaO, zonaD string
	rep, ctrl    [2]string
}{
	{"A", "A", [2]string{"puerto", "baron"}, [2]string{"miramar", "vinadelmar"}},
	{"A", "B", [2]string{"puerto", "quilpue"}, [2]string{"miramar", "elsol"}},
	{"A", "C", [2]string{"puerto", "limache"}, [2]string{"recreo", "limache"}},
	{"B", "A", [2]string{"quilpue", "puerto"}, [2]string{"elsol", "baron"}},
	{"B", "B", [2]string{"quilpue", "villaalemana"}, [2]string{"elsol", "sargentoaldea"}},
	{"B", "C", [2]string{"quilpue", "limache"}, [2]string{"penablanca", "limache"}},
	{"C", "A", [2]string{"limache", "puerto"}, [2]string{"limache", "miramar"}},
	{"C", "B", [2]string{"limache", "quilpue"}, [2]string{"limache", "elsol"}},
	// C→C no existe como tramo real (C = solo Limache)
}

func claveCaptura(origen, destino, tipo, perfil string) string {
	return origen + "|" + destino + "|" + tipo + "|" + perfil
}

// capturasExistentes indexa las tarifas ya capturadas (deriva el slug del
// perfil para las entradas antiguas que no traen "perfil").
func capturasExistentes(d *Data) map[string]int {
	m := make(map[string]int, len(d.Tarifas))
	for i := range d.Tarifas {
		t := &d.Tarifas[i]
		perfil := t.Perfil
		if perfil == "" {
			perfil = d.slugPerfil(t.Pasajero)
		}
		m[claveCaptura(t.Origen, t.Destino, t.Tipo, perfil)] = t.CLP
	}
	return m
}

func buildPlanTarifas(d *Data, full bool) []planTarifa {
	existentes := capturasExistentes(d)
	bySlug := make(map[string]Station, len(d.Estaciones))
	for _, st := range d.Estaciones {
		bySlug[st.Slug] = st
	}

	var pares [][2]Station
	if full {
		// barrido literal: los 21×20 tramos ordenados
		for _, o := range d.Estaciones {
			for _, dst := range d.Estaciones {
				if o.APIID == dst.APIID {
					continue
				}
				pares = append(pares, [2]Station{o, dst})
			}
		}
	} else {
		for _, c := range combosZonas {
			for _, par := range [][2]string{c.rep, c.ctrl} {
				if so, ok := bySlug[par[0]]; ok {
					if sd, ok2 := bySlug[par[1]]; ok2 {
						pares = append(pares, [2]Station{so, sd})
					}
				}
			}
		}
	}

	var plan []planTarifa
	for _, par := range pares {
		for _, p := range d.Perfiles {
			for _, fr := range []struct {
				tipo string
				id   int
			}{{"punta", 12}, {"fuera_de_punta", 13}} {
				k := claveCaptura(par[0].Nombre, par[1].Nombre, fr.tipo, p.Slug)
				if _, ya := existentes[k]; ya {
					continue
				}
				plan = append(plan, planTarifa{par[0], par[1], p, fr.tipo, fr.id})
			}
		}
	}
	sort.Slice(plan, func(i, j int) bool {
		a, b := plan[i], plan[j]
		if a.From.APIID != b.From.APIID {
			return a.From.APIID < b.From.APIID
		}
		if a.To.APIID != b.To.APIID {
			return a.To.APIID < b.To.APIID
		}
		if a.Perfil.ID != b.Perfil.ID {
			return a.Perfil.ID < b.Perfil.ID
		}
		return a.Tipo < b.Tipo
	})
	return plan
}

// ---------- ejecución del sync ----------

type consultaMS4 struct {
	st        Station
	destino   int    // apiId del destino de consulta (1 = Puerto, 20 = hacia Limache)
	direccion string // etiqueta de almacenamiento
}

type reporteSync struct {
	Archivo          string   `json:"archivo"`
	Requests         int      `json:"requests"`
	DuracionSeg      float64  `json:"duracion_seg"`
	FranjasCambiadas bool     `json:"franjas_cambiadas"`
	EstacionesOk     int      `json:"estaciones_ok"`
	SalidasOk        int      `json:"salidas_ok"`
	TarifasNuevas    int      `json:"tarifas_nuevas"`
	TarifasPrevias   int      `json:"tarifas_previas"`
	Discrepancias    []string `json:"discrepancias"`
	Aviso            string   `json:"aviso,omitempty"`
	Abortado         bool     `json:"abortado"`
}

func runSync(data *Data, dataPath string, delayMs int, full, dry, asJSON bool) {
	if dataPath == "" {
		fail("--sync necesita un merval.json editable en disco ($MERVAL_DATA, ./merval.json, ./src/merval.json o junto al binario); hoy se cargaron los datos incrustados")
	}
	if delayMs < efeRetrasoMin {
		delayMs = efeRetrasoMin
	}

	// plan de consultas
	var ms4Plan []consultaMS4
	for _, st := range data.Estaciones {
		if st.APIID > 1 {
			ms4Plan = append(ms4Plan, consultaMS4{st, 1, "hacia_puerto"})
		}
		if st.APIID < 21 {
			ms4Plan = append(ms4Plan, consultaMS4{st, 20, "hacia_limache"})
		}
	}
	planTar := buildPlanTarifas(data, full)
	totalReq := 2 + len(ms4Plan) + len(planTar)

	if dry {
		fmt.Printf("🔄 --sync (dry run) · %s\n", dataPath)
		fmt.Printf("   franjas: 1 · estaciones: 1 · próximos trenes: %d · tarifas: %d → %d requests\n",
			len(ms4Plan), len(planTar), totalReq)
		fmt.Printf("   pausa %d ms → ~%s de consultas\n", delayMs,
			(time.Duration(totalReq*delayMs) * time.Millisecond).Truncate(time.Second).String())
		if full {
			fmt.Println("   ⚠ modo --sync-full: barrido completo de tramos (pesado para el servidor)")
		} else {
			fmt.Println("   tarifas por combinación de zonas (representante + control) × 5 perfiles × 2 franjas")
			fmt.Printf("   capturas previas que se omiten: %d\n", len(capturasExistentes(data)))
		}
		return
	}

	auth, err := loadEFEAuth(dataPath)
	if err != nil {
		fail("%v", err)
	}
	cli := newSyncClient(auth, delayMs)
	rep := reporteSync{Archivo: dataPath, TarifasPrevias: len(data.Tarifas), Discrepancias: []string{}}
	inicio := time.Now()
	if !asJSON {
		fmt.Printf("🔄 merval --sync · actualizando %s\n", dataPath)
		fmt.Printf("   UA %s (simula la app EFE) · pausa %d ms · reintento ×3 con backoff\n", efeUserAgent, delayMs)
	}

	// ---- fase 1: franjas oficiales (getBlockScheduleService) ----
	franjasNuevas, franjasCambiadas, aviso := syncFranjas(cli, data, asJSON)
	rep.FranjasCambiadas = franjasCambiadas

	// ---- fase 2: estaciones (getStations) ----
	rep.EstacionesOk = syncEstaciones(cli, data, asJSON)

	// ---- fase 3: próximos trenes por estación (ms4) ----
	tr, salidasOK := syncSalidas(cli, data, ms4Plan, asJSON)
	rep.SalidasOk = salidasOK

	// ---- fase 4: tarifas (calculateTariff) ----
	nuevas, discrep := syncTarifas(cli, data, planTar, asJSON)
	rep.TarifasNuevas = len(nuevas)
	rep.Discrepancias = discrep
	if aviso != "" {
		rep.Aviso = aviso
	}

	rep.Requests = cli.total
	rep.DuracionSeg = time.Since(inicio).Seconds()
	rep.Abortado = cli.aborted

	// ---- escritura quirúrgica de merval.json ----
	var escrito string
	var errEscribe error
	if !cli.aborted && (len(nuevas) > 0 || franjasCambiadas || tr != nil) {
		escrito, errEscribe = aplicarSync(dataPath, franjasNuevas, franjasCambiadas, nuevas, tr)
	}
	if errEscribe != nil {
		rep.Aviso = strings.TrimSpace(rep.Aviso + " " + errEscribe.Error())
	}

	if asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return
	}

	fmt.Printf("\n📊 %d requests en %s", rep.Requests,
		(time.Duration(rep.DuracionSeg * float64(time.Second))).Truncate(time.Second).String())
	if cli.aborted {
		fmt.Print(" · ⚠ ABORTADO por fallos consecutivos")
	}
	fmt.Println()
	fmt.Printf("   franjas: %s · estaciones: %d/21 · próximos trenes reales: %d\n",
		estadoFranja(franjasCambiadas, aviso), rep.EstacionesOk, rep.SalidasOk)
	fmt.Printf("   tarifas: %d previas + %d nuevas = %d · discrepancias con la fórmula: %d\n",
		rep.TarifasPrevias, rep.TarifasNuevas, rep.TarifasPrevias+rep.TarifasNuevas, len(rep.Discrepancias))
	for _, dsc := range rep.Discrepancias {
		fmt.Printf("     ⚠ %s\n", dsc)
	}
	switch {
	case escrito != "":
		fmt.Printf("💾 %s actualizado\n", escrito)
	case errEscribe != nil:
		fmt.Printf("⚠ no se escribió: %v\n", errEscribe)
	default:
		fmt.Println("ℹ sin cambios que escribir (todo ya estaba capturado)")
	}
	if len(cli.errores) > 0 {
		fmt.Printf("   errores puntuales: %s\n", strings.Join(cli.errores, " · "))
	}
}

func estadoFranja(cambiadas bool, aviso string) string {
	if aviso != "" {
		return "⚠ " + aviso
	}
	if cambiadas {
		return "actualizadas"
	}
	return "sin cambios"
}

// syncFranjas consulta las franjas punta/fuera oficiales y las compara con
// las de merval.json. Solo propone reemplazo si EFE tilea el día completo
// sin huecos (para no romper franjaTarifaria()).
func syncFranjas(cli *syncClient, d *Data, asJSON bool) ([]Franja, bool, string) {
	if !asJSON {
		fmt.Print("\n[1/4] franjas oficiales (getBlockScheduleService)… ")
	}
	raw, err := cli.do("POST", efeAPIBase+"getBlockScheduleService?serviceId="+strconv.Itoa(d.Linea.ServiceID), nil, true)
	if err != nil {
		if !asJSON {
			fmt.Printf("✗ %v\n", err)
		}
		return nil, false, err.Error()
	}
	var r respBlockSchedule
	if err := json.Unmarshal(raw, &r); err != nil || !r.Ok {
		if !asJSON {
			fmt.Print("✗ respuesta inesperada\n")
		}
		return nil, false, "respuesta inesperada de getBlockScheduleService"
	}
	var nuevas []Franja
	for _, b := range r.Data {
		tipo := "fuera_de_punta"
		if strings.EqualFold(b.RateName, "Punta") {
			tipo = "punta"
		}
		nuevas = append(nuevas, Franja{tipo, b.HourStart, b.HourEnd})
	}
	ordenarFranjas(nuevas)
	if !tileaDia(nuevas) {
		if !asJSON {
			fmt.Printf("⚠ huecos en las franjas de EFE (%d bloques); se conservan las actuales\n", len(nuevas))
		}
		return nil, false, "franjass de EFE con huecos; se conservan las actuales"
	}
	if franjasIguales(nuevas, d.Franjas) {
		if !asJSON {
			fmt.Printf("✓ sin cambios (%s)\n", resumenFranjas(nuevas))
		}
		return nil, false, ""
	}
	if !asJSON {
		fmt.Printf("✓ actualizadas: %s\n", resumenFranjas(nuevas))
	}
	return nuevas, true, ""
}

// tileaDia exige que las franjas cubran 06:00→23:59 contiguos.
func tileaDia(fs []Franja) bool {
	if len(fs) == 0 {
		return false
	}
	cursor := 0
	for i, f := range fs {
		desde, ok1 := parseHHMM(f.Desde)
		hasta, ok2 := parseHHMM(f.Hasta)
		if !ok1 || !ok2 {
			return false
		}
		if i == 0 {
			cursor = desde
		}
		if desde != cursor || hasta < desde {
			return false
		}
		cursor = hasta + 1
	}
	return fs[len(fs)-1].Hasta == "23:59"
}

func ordenarFranjas(fs []Franja) {
	sort.Slice(fs, func(i, j int) bool {
		if fs[i].Desde != fs[j].Desde {
			return fs[i].Desde < fs[j].Desde
		}
		return fs[i].Tipo < fs[j].Tipo
	})
}

func franjasIguales(a, b []Franja) bool {
	if len(a) != len(b) {
		return false
	}
	ka := append([]Franja(nil), a...)
	kb := append([]Franja(nil), b...)
	ordenarFranjas(ka)
	ordenarFranjas(kb)
	for i := range ka {
		if ka[i] != kb[i] {
			return false
		}
	}
	return true
}

func resumenFranjas(fs []Franja) string {
	var partes []string
	for _, f := range fs {
		partes = append(partes, f.Tipo+" "+f.Desde+"–"+f.Hasta)
	}
	return strings.Join(partes, ", ")
}

// syncEstaciones verifica el mapeo stationId/apiId/nombre contra EFE. No
// reescribe coordenadas (las del JSON están calibradas a los 43 km).
func syncEstaciones(cli *syncClient, d *Data, asJSON bool) int {
	if !asJSON {
		fmt.Print("[2/4] estaciones (getStations)… ")
	}
	raw, err := cli.do("POST", efeAPIBase+"getStations?serviceId="+strconv.Itoa(d.Linea.ServiceID), nil, true)
	if err != nil {
		if !asJSON {
			fmt.Printf("✗ %v\n", err)
		}
		return 0
	}
	var r respGetStations
	if err := json.Unmarshal(raw, &r); err != nil || !r.Ok {
		if !asJSON {
			fmt.Print("✗ respuesta inesperada\n")
		}
		return 0
	}
	porID := make(map[int]string, len(r.Data))
	for _, s := range r.Data {
		porID[s.ApiID] = s.StationName
	}
	ok := 0
	for _, st := range d.Estaciones {
		if porID[st.APIID] != "" {
			ok++
		}
	}
	if !asJSON {
		if ok == len(d.Estaciones) {
			fmt.Printf("✓ %d/%d coinciden (stationId/apiId)\n", ok, len(d.Estaciones))
		} else {
			fmt.Printf("⚠ %d/%d — revisar altas/renombres en EFE\n", ok, len(d.Estaciones))
		}
	}
	return ok
}

// syncSalidas consulta ms4 por estación y dirección (mismos args que la app:
// idDestino=1 hacia Puerto, idDestino=20 hacia Limache) y arma la instantánea
// de tiempo real.
func syncSalidas(cli *syncClient, d *Data, plan []consultaMS4, asJSON bool) (*tiempoRealJSON, int) {
	if !asJSON {
		fmt.Printf("[3/4] próximos trenes reales (ms4, %d consultas)…\n", len(plan))
	}
	tipoDia, _ := d.dayTypeFor(time.Now())
	tr := &tiempoRealJSON{
		Fecha:   time.Now().Format("2006-01-02 15:04:05"),
		TipoDia: tipoDia,
		Fuente:  "ms4.metrovalparaiso.cl (RPC oficial, mismos args que la app EFE v1.26.7)",
		Salidas: map[string]map[string][]servicioMS4{},
	}
	ok := 0
	for _, q := range plan {
		if tr.Salidas[q.st.Slug] == nil {
			tr.Salidas[q.st.Slug] = map[string][]servicioMS4{}
		}
		arg := url.QueryEscape(fmt.Sprintf(`{"idOrigen":%d,"idDestino":%d}`, idMS4(q.st.APIID), idDestinoMS4(q.destino)))
		raw, err := cli.do("GET", efeMS4Base+arg, nil, false)
		if err != nil {
			if !asJSON {
				fmt.Printf("     ⚠ %s %s: %v\n", q.st.Nombre, q.direccion, err)
			}
			cli.errores = append(cli.errores, q.st.Slug+" "+q.direccion)
			continue
		}
		var r respMS4
		if err := json.Unmarshal(raw, &r); err != nil || len(r.Object.Servicios) == 0 {
			continue
		}
		tr.Salidas[q.st.Slug][q.direccion] = r.Object.Servicios
		if r.Message.Operability.Via1 != "" {
			tr.Operatividad.Via1 = r.Message.Operability.Via1
			tr.Operatividad.Via2 = r.Message.Operability.Via2
			tr.Operatividad.Dia = r.Message.Operability.Day
			tr.Operatividad.Activo = r.Message.ServiceState.IsActive
			if r.Message.ServiceState.IsActive != 1 {
				tr.Operatividad.Aviso = r.Message.ServiceState.WarningMessage
			}
		}
		ok++
		if !asJSON && q.st.APIID <= 3 { // muestra de las primeras estaciones
			var txt []string
			for _, s := range r.Object.Servicios {
				txt = append(txt, fmt.Sprintf("%s %s (%s)", s.Tiempo, s.Hasta, s.Tipo))
			}
			fmt.Printf("     %s %s: %s\n", q.st.Nombre, q.direccion, strings.Join(txt, " · "))
		}
	}
	if !asJSON {
		fmt.Printf("     ✓ %d consultas con servicios\n", ok)
	}
	return tr, ok
}

// syncTarifas consulta calculateTariff por cada (tramo × perfil × franja) del
// plan, compara con la fórmula y devuelve las entradas nuevas.
func syncTarifas(cli *syncClient, d *Data, plan []planTarifa, asJSON bool) ([]Tarifa, []string) {
	if !asJSON {
		fmt.Printf("[4/4] tarifas (calculateTariff, %d consultas)…\n", len(plan))
	}
	var nuevas []Tarifa
	var discrep []string
	for _, it := range plan {
		if cli.aborted {
			break
		}
		form := url.Values{}
		form.Set("serviceId", strconv.Itoa(d.Linea.ServiceID))
		form.Set("passengerType", strconv.Itoa(it.Perfil.ID))
		form.Set("typeTariff", strconv.Itoa(it.TypeTariff))
		form.Set("origin", strconv.Itoa(it.From.StationID))
		form.Set("destination", strconv.Itoa(it.To.StationID))
		raw, err := cli.do("POST", efeAPIBase+"calculateTariff", strings.NewReader(form.Encode()), true)
		if err != nil {
			if !asJSON {
				fmt.Printf("     ⚠ %s→%s %s %s: %v\n", it.From.Nombre, it.To.Nombre, it.Tipo, it.Perfil.Slug, err)
			}
			cli.errores = append(cli.errores, fmt.Sprintf("%s→%s %s", it.From.Slug, it.To.Slug, it.Perfil.Slug))
			continue
		}
		var r respCalculateTariff
		if err := json.Unmarshal(raw, &r); err != nil || !r.Ok || len(r.Data) == 0 {
			continue
		}
		clp, err := strconv.Atoi(strings.ReplaceAll(r.Data[0].Price, ".", ""))
		if err != nil {
			continue
		}
		nuevas = append(nuevas, Tarifa{
			Origen: it.From.Nombre, Destino: it.To.Nombre, Tipo: it.Tipo,
			Perfil: it.Perfil.Slug, Pasajero: it.Perfil.ID, CLP: clp,
		})
		// validar contra la fórmula inferida
		marca := "= fórmula"
		if fi := d.tarifaFormula(it.From, it.To, it.Perfil.Slug, it.Tipo); fi != nil && fi.CLP != clp {
			marca = fmt.Sprintf("≠ fórmula ($%d)", fi.CLP)
			discrep = append(discrep, fmt.Sprintf("%s→%s %s %s: EFE $%d vs fórmula $%d",
				it.From.Nombre, it.To.Nombre, it.Tipo, it.Perfil.Slug, clp, fi.CLP))
		}
		if !asJSON {
			fmt.Printf("     ✓ %s → %s · %s · %s · $%s %s\n",
				it.From.Nombre, it.To.Nombre, it.Tipo, it.Perfil.Slug, r.Data[0].Price, marca)
		}
	}
	return nuevas, discrep
}

// ---------- escritura quirúrgica de merval.json ----------
//
// El archivo es data versionada: se reemplazan SOLO las secciones afectadas
// (splices por offsets) y las entradas nuevas de tarifas se agregan al final
// del arreglo existente, en el estilo del archivo (2 espacios, "clave":
// valor). Nada más se toca, byte a byte.

// findTopValue ubica el valor del top-level "key" en el texto pretty JSON.
// Devuelve [inicio, fin) del valor (sin la coma posterior).
func findTopValue(text, key string) (int, int, bool) {
	marca := "\n  \"" + key + "\": "
	i := strings.Index(text, marca)
	if i < 0 {
		return 0, 0, false
	}
	ini := i + len(marca)
	if ini >= len(text) {
		return 0, 0, false
	}
	abre := text[ini]
	var cierra byte
	switch abre {
	case '[':
		cierra = ']'
	case '{':
		cierra = '}'
	default:
		return 0, 0, false
	}
	prof := 0
	inStr := false
	esc := false
	for j := ini; j < len(text); j++ {
		ch := text[j]
		if inStr {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case abre:
			prof++
		case cierra:
			prof--
			if prof == 0 {
				return ini, j + 1, true
			}
		}
	}
	return 0, 0, false
}

// estiloJSON re-formatea la salida de json.MarshalIndent al estilo del
// archivo: espacio tras los dos puntos de las claves ("clave": valor).
func estiloJSON(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	out := make([]byte, 0, len(b)+32)
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		ch := b[i]
		if inStr {
			out = append(out, ch)
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			out = append(out, ch)
			continue
		}
		if ch == ':' && len(out) > 0 && out[len(out)-1] == '"' {
			out = append(out, ':', ' ')
			// saltar espacios que ya haya puesto MarshalIndent
			for i+1 < len(b) && b[i+1] == ' ' {
				i++
			}
			continue
		}
		out = append(out, ch)
	}
	return string(out), nil
}

// sangrarDesp desplaza n espacios todas las líneas salvo la primera (el
// valor va inline tras "clave": en el archivo).
func sangrarDesp(s string, n int) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		if lines[i] != "" {
			lines[i] = strings.Repeat(" ", n) + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

func q(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// formatoTarifa da el texto de una entrada de tarifas en el estilo exacto
// del archivo (4 espacios para la llave, 6 para los campos).
func formatoTarifa(t Tarifa) string {
	var b strings.Builder
	b.WriteString("    {\n")
	fmt.Fprintf(&b, "      \"origen\": %s,\n", q(t.Origen))
	fmt.Fprintf(&b, "      \"destino\": %s,\n", q(t.Destino))
	fmt.Fprintf(&b, "      \"tipo\": %s,\n", q(t.Tipo))
	fmt.Fprintf(&b, "      \"perfil\": %s,\n", q(t.Perfil))
	fmt.Fprintf(&b, "      \"tipoPasajero\": %d,\n", t.Pasajero)
	fmt.Fprintf(&b, "      \"precioCLP\": %d\n", t.CLP)
	b.WriteString("    }")
	return b.String()
}

// aplicarSync escribe merval.json: franjas (si cambiaron), tarifas nuevas
// (append al arreglo) y la sección tiempoReal (tras tarifas). Valida el
// resultado antes de tocar el archivo.
func aplicarSync(dataPath string, franjas []Franja, franjasCambiadas bool, nuevas []Tarifa, tr *tiempoRealJSON) (string, error) {
	raw, err := os.ReadFile(dataPath)
	if err != nil {
		return "", err
	}
	text := string(raw)

	if franjasCambiadas && franjas != nil {
		ini, fin, ok := findTopValue(text, "franjasTarifarias")
		if !ok {
			return "", errors.New("no se encontró la sección franjasTarifarias")
		}
		val, err := estiloJSON(franjas)
		if err != nil {
			return "", err
		}
		text = text[:ini] + sangrarDesp(val, 2) + text[fin:]
	}

	if len(nuevas) > 0 {
		ini, fin, ok := findTopValue(text, "tarifas")
		if !ok {
			return "", errors.New("no se encontró la sección tarifas")
		}
		cierre := ini + strings.LastIndex(text[ini:fin], "]")
		if cierre < ini {
			return "", errors.New("sección tarifas malformada")
		}
		// contenido sin la ']' final ni espacios: "[\n    {…},\n    {…}"
		contenido := strings.TrimRight(text[ini:cierre], " \t\n")
		sep := ",\n"
		if strings.TrimSpace(contenido[1:]) == "" { // arreglo vacío
			sep = "\n"
		}
		var bloques []string
		for _, t := range nuevas {
			bloques = append(bloques, formatoTarifa(t))
		}
		text = text[:ini] + contenido + sep + strings.Join(bloques, ",\n") + "\n  ]" + text[fin:]
	}

	if tr != nil {
		val, err := estiloJSON(tr)
		if err != nil {
			return "", err
		}
		val = sangrarDesp(val, 2)
		if ini, fin, ok := findTopValue(text, "tiempoReal"); ok {
			text = text[:ini] + val + text[fin:]
		} else {
			_, finTar, ok := findTopValue(text, "tarifas")
			if !ok {
				return "", errors.New("no se encontró la sección tarifas para anclar tiempoReal")
			}
			text = text[:finTar] + ",\n  \"tiempoReal\": " + val + text[finTar:]
		}
	}

	if !json.Valid([]byte(text)) {
		return "", errors.New("el JSON resultante no valida; no se escribió nada")
	}
	if err := os.WriteFile(dataPath, []byte(text), 0o644); err != nil {
		return "", err
	}
	return dataPath, nil
}
