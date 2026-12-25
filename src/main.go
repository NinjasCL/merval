// merval — consulta offline del Tren Limache-Puerto (Merval, Chile).
//
// No llama a ninguna API: todos los datos viven en src/merval.json
// (junto al código, porque go:embed lo incrusta en el binario; en disco es
// actualizable vía $MERVAL_DATA, ./merval.json, ./src/merval.json o un
// merval.json junto al ejecutable).
//
// Uso:
//
//	merval --from elsol --to puerto                 próximo tren (ahora)
//	merval --from limache --to puerto --at 07:15    a una hora dada
//	merval --from vina --to limache --perfil estudiante
//	merval --from elsol --to puerto --json          salida para LLM/tooling
//	merval --sync                                   actualizar merval.json desde los servicios EFE
//	merval --api sol                                próximos trenes reales desde el servidor EFE
//	merval --stations | --search quilpue | --tarifas | --info
package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

//go:embed merval.json
var embeddedJSON []byte

//go:embed panel.template.html
var panelTemplate string

//go:embed fotos
var fotosFS embed.FS

// ---------- modelos ----------

// Ficha de estación desde getStationData de la app EFE: equipamientos
// (🚲 EFE Bike, ♿, 📶…), combinaciones de transporte y entornos (POIs).
type Equipo struct {
	Tipo   string `json:"tipo"`
	Nombre string `json:"nombre"`
}

type Combinacion struct {
	Tipo        string `json:"tipo"`
	Descripcion string `json:"descripcion"`
}

type Entorno struct {
	Nombre    string   `json:"nombre"`
	Lat       *float64 `json:"lat,omitempty"`
	Lng       *float64 `json:"lng,omitempty"`
	Direccion string   `json:"direccion,omitempty"`
}

// iconoEquipo mapea los equipamientos oficiales a íconos.
func iconoEquipo(nombre string) string {
	switch nombre {
	case "EFE Bike":
		return "🚲"
	case "Wifi":
		return "📶"
	case "Discapacidad":
		return "♿"
	case "Cajero automático":
		return "🏧"
	case "Vendomática":
		return "🥤"
	case "Reclamos":
		return "📣"
	case "Castaño":
		return "☕"
	}
	return ""
}

// iconoCombinacion mapea los tipos de conexión de transporte a íconos.
func iconoCombinacion(tipo string) string {
	switch tipo {
	case "Combinaciones":
		return "🔁"
	case "Colectivos":
		return "🚐"
	case "Buses Interurbanos":
		return "🚌"
	case "Buses Locales":
		return "🚏"
	}
	return "•"
}

// iconosEquipo resume los equipamientos de la estación en íconos.
func (s *Station) iconosEquipo() string {
	var b strings.Builder
	for _, e := range s.Equipamiento {
		if ic := iconoEquipo(e.Nombre); ic != "" {
			b.WriteString(ic)
		}
	}
	return b.String()
}

// resumenEntornos junta los nombres de los POIs (máx. 5 + conteo).
func resumenEntornos(es []Entorno) string {
	const max = 5
	nombres := make([]string, 0, len(es))
	for i, e := range es {
		if i == max {
			nombres = append(nombres, fmt.Sprintf("… (+%d entornos)", len(es)-max))
			break
		}
		nombres = append(nombres, e.Nombre)
	}
	return strings.Join(nombres, " · ")
}

type Station struct {
	APIID         int           `json:"apiId"`
	StationID     int           `json:"stationId"`
	Nombre        string        `json:"nombre"`
	Slug          string        `json:"slug"`
	Alias         []string      `json:"alias,omitempty"`
	Comuna        string        `json:"comuna"`
	Region        string        `json:"region"`
	Direccion     string        `json:"direccion"`
	Lat           float64       `json:"lat"`
	Lng           float64       `json:"lng"`
	KmDesdePuerto float64       `json:"kmDesdePuerto,omitempty"`
	Equipamiento  []Equipo      `json:"equipamiento,omitempty"`
	Combinaciones []Combinacion `json:"combinaciones,omitempty"`
	Entornos      []Entorno     `json:"entornos,omitempty"`
	Calles        []string      `json:"calles,omitempty"`
}

type Override struct {
	Estacion      string `json:"estacion"`
	Desde         string `json:"desde"`
	Hasta         string `json:"hasta"`
	FrecuenciaMin int    `json:"frecuenciaMin"`
}

type Direction struct {
	Primer     string     `json:"primerServicio"`
	Ultimo     string     `json:"ultimoServicio"`
	Frecuencia string     `json:"frecuencia"`
	Base       int        `json:"frecuenciaBaseMin"`
	Reglas     []string   `json:"reglas"`
	Overrides  []Override `json:"overrides"`
}

type Franja struct {
	Tipo  string `json:"tipo"`
	Desde string `json:"desde"`
	Hasta string `json:"hasta"`
}

type Tarifa struct {
	Origen   string `json:"origen"`
	Destino  string `json:"destino"`
	Tipo     string `json:"tipo"`
	Perfil   string `json:"perfil,omitempty"`
	Pasajero int    `json:"tipoPasajero"`
	CLP      int    `json:"precioCLP"`
}

type Zona struct {
	ApiIDs []int  `json:"apiIds"`
	Nombre string `json:"nombre"`
}

type CeldaTarifa struct {
	Punta        int    `json:"punta"`
	FueraDePunta int    `json:"fueraDePunta"`
	Fuente       string `json:"fuente"`
}

type FormulaTarifaria struct {
	BasePunta        int            `json:"basePunta"`
	BaseFueraDePunta int            `json:"baseFueraDePunta"`
	SuplementoPunta  int            `json:"suplementoPunta"`
	ValorZona        map[string]int `json:"valorZona"`
	// ValorMismaZona: lo que se cobra por un tramo dentro de una misma zona,
	// independiente del valor nominal de esa zona (EFE cobra B↔B = $610/$510,
	// no base+B = $670/$570; capturado por --sync 2026-12-24).
	ValorMismaZona int    `json:"valorMismaZona,omitempty"`
	Redondeo       string `json:"redondeo"`
	InferidoDe     string `json:"inferidoDe"`
}

type ModeloTarifario struct {
	Zonas        map[string]Zona        `json:"zonas"`
	Matriz       map[string]CeldaTarifa `json:"matriz"`
	RatiosPerfil map[string]float64     `json:"ratiosPerfil"`
	Formula      FormulaTarifaria       `json:"formula"`
	Nota         string                 `json:"nota"`
}

type Perfil struct {
	ID     int    `json:"id"`
	Slug   string `json:"slug"`
	Nombre string `json:"nombre"`
}

type Parametros struct {
	VelocidadKmH       float64 `json:"velocidadComercialKmH"`
	CaminataKmH        float64 `json:"caminataKmH"`
	FactorRutaPie      float64 `json:"factorRutaPie"`
	FactorRutaVehiculo float64 `json:"factorRutaVehiculo"`
	Vehiculo           struct {
		BaseKmH         float64 `json:"baseKmH"`
		IncrementoPorKm float64 `json:"incrementoPorKm"`
		MaxKmH          float64 `json:"maxKmH"`
	} `json:"vehiculo"`
	Viaje struct {
		VelocidadMovilKmH float64 `json:"velocidadMovilKmH"`
		DetencionSeg      float64 `json:"detencionPorEstacionSeg"`
		CalibradoCon      string  `json:"calibradoCon"`
		Nota              string  `json:"nota"`
	} `json:"viaje"`
	Nota      string `json:"notaVelocidad"`
	NotaRutas string `json:"notaRutas"`
}

// velVehiculoKmH estima la velocidad promedio alcanzable en vehículo para un
// recorrido urbano de la distancia indicada: arranca lento (semáforos, cruces,
// congestión) y gana velocidad en tramos más largos, con tope.
func (p *Parametros) velVehiculoKmH(distKm float64) float64 {
	base, inc, max := p.Vehiculo.BaseKmH, p.Vehiculo.IncrementoPorKm, p.Vehiculo.MaxKmH
	if base <= 0 {
		base = 18
	}
	if inc <= 0 {
		inc = 0.8
	}
	if max <= 0 {
		max = 50
	}
	v := base + inc*distKm
	if v > max {
		v = max
	}
	return v
}

type Conexion struct {
	Nombre        string `json:"nombre"`
	Slug          string `json:"slug"`
	DesdeEstacion string `json:"desdeEstacion"` // estación de combinación (slug)
	Medio         string `json:"medio"`         // bus
	SuplementoCLP int    `json:"suplementoCLP"` // sumado al tren (tarifa integrada)
	BusSoloCLP    int    `json:"busSoloCLP"`    // bus solo desde Limache (sin tren)
	ViajeMin      int    `json:"viajeMin"`      // tiempo estimado del bus
	Frecuencia    string `json:"frecuencia"`
	Nota          string `json:"nota,omitempty"`
}

type Data struct {
	Linea struct {
		Nombre      string `json:"nombre"`
		Servicio    string `json:"servicio"`
		ServiceID   int    `json:"serviceId"`
		Km          int    `json:"kilometros"`
		Estaciones  int    `json:"estacionesTotales"`
		Descripcion string `json:"descripcion"`
	} `json:"linea"`
	Estaciones      []Station                       `json:"estaciones"`
	Horarios        map[string]map[string]Direction `json:"horarios"`
	Franjas         []Franja                        `json:"franjasTarifarias"`
	Tarifas         []Tarifa                        `json:"tarifas"`
	ForzarFormula   bool                            `json:"-"` // --formula: what-if, ignora capturas
	ModeloTarifario ModeloTarifario                 `json:"modeloTarifario"`
	Perfiles        []Perfil                        `json:"perfilesPasajero"`
	Parametros      Parametros                      `json:"parametrosEstimacion"`
	Feriados        map[string]string               `json:"feriados"`
	Conexiones      []Conexion                      `json:"conexiones,omitempty"`
	Meta            struct {
		Fuente     string `json:"fuente"`
		Version    string `json:"versionHorario"`
		Capturado  string `json:"capturado"`
		Sitio      string `json:"sitio,omitempty"` // URL canónica del panel (SEO/OG/Twitter)
		Valoracion struct {
			Valor float64 `json:"valor,omitempty"` // ratingValue (1-5)
			Votos int     `json:"votos,omitempty"` // ratingCount
		} `json:"valoracion,omitempty"` // JSON-LD aggregateRating; omitirla si no hay datos reales
		Aviso string `json:"aviso"`
	} `json:"meta"`
}

// ---------- salida ----------

type Salida struct {
	Salida          string `json:"salida"`
	EnMin           int    `json:"en_min"` // minutos hasta la salida desde la hora de consulta
	LlegadaEstimada string `json:"llegada_estimada"`
	ViajeMin        int    `json:"viaje_min"`
}

// enTexto humaniza los minutos restantes
func enTexto(m int) string {
	if m <= 0 {
		return "¡ahora!"
	}
	return fmt.Sprintf("en %d min", m)
}

type TarifaInfo struct {
	Perfil  string `json:"perfil"`
	Origen  string `json:"origen"`
	Destino string `json:"destino"`
	Tipo    string `json:"tipo"`          // punta | fuera_de_punta
	CLP     int    `json:"clp,omitempty"` // 0/omitido = sin datos
	Fuente  string `json:"fuente"`        // capturada | matriz_zonas | sin_datos_capturados
}

type Result struct {
	Linea             string        `json:"linea"`
	Desde             string        `json:"desde"`
	DesdeGPS          *GPSPoint     `json:"desde_gps,omitempty"`
	Hacia             string        `json:"hacia"`
	HaciaGPS          *GPSPoint     `json:"hacia_gps,omitempty"`
	Direccion         string        `json:"direccion"`
	TipoDia           string        `json:"tipo_dia"`
	Festivo           string        `json:"festivo,omitempty"`
	FechaConsulta     string        `json:"fecha_consulta"`
	HoraConsulta      string        `json:"hora_consulta"`
	FrecuenciaMin     int           `json:"frecuencia_min"`
	FrecuenciaDetalle string        `json:"frecuencia_detalle"`
	PrimerServicio    string        `json:"primer_servicio"`
	UltimoServicio    string        `json:"ultimo_servicio"`
	DistanciaKm       float64       `json:"distancia_km"`
	ViajeMin          int           `json:"viaje_min_estimado"`
	Salidas           []Salida      `json:"salidas"`
	Perfil            string        `json:"perfil"` // "" = todos
	Tarifas           []*TarifaInfo `json:"tarifas"`
	Notas             []string      `json:"notas"`
}

// ---------- utilidades ----------

var deaccent = map[rune]rune{
	'á': 'a', 'é': 'e', 'í': 'i', 'ó': 'o', 'ú': 'u', 'ü': 'u', 'ñ': 'n',
	'Á': 'a', 'É': 'e', 'Í': 'i', 'Ó': 'o', 'Ú': 'u', 'Ü': 'u', 'Ñ': 'n',
}

func slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if repl, ok := deaccent[r]; ok {
			r = repl
		}
		if (unicode.IsLetter(r) && r < 128) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func fmtMin(total int) string {
	total = total % (24 * 60)
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

// loadDataWithPath devuelve los datos y la ruta del archivo usado ("" si se
// cargó el incrustado). Orden: 1) $MERVAL_DATA  2) ./merval.json  3) ./src/merval.json
// (fuente del repo)  4) junto al binario (y su src/)  5) incrustado.
func loadDataWithPath() (Data, string) {
	candidates := []string{}
	if p := os.Getenv("MERVAL_DATA"); p != "" {
		candidates = append(candidates, p)
	}
	candidates = append(candidates, "merval.json", filepath.Join("src", "merval.json"))
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates,
			filepath.Join(filepath.Dir(exe), "merval.json"),
			filepath.Join(filepath.Dir(exe), "src", "merval.json"))
	}
	for _, p := range candidates {
		if raw, err := os.ReadFile(p); err == nil {
			var d Data
			if json.Unmarshal(raw, &d) == nil {
				return d, p
			}
		}
	}
	var d Data
	if err := json.Unmarshal(embeddedJSON, &d); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR: datos incrustados inválidos:", err)
		os.Exit(1)
	}
	return d, ""
}

func (d *Data) resolve(q string) (Station, []string) {
	sq := slugify(q)
	var cands []Station
	for _, st := range d.Estaciones {
		if st.Slug == sq {
			return st, nil
		}
		for _, a := range st.Alias {
			if slugify(a) == sq {
				return st, nil
			}
		}
	}
	for _, st := range d.Estaciones {
		if strings.Contains(st.Slug, sq) || strings.Contains(sq, st.Slug) {
			cands = append(cands, st)
		}
	}
	if len(cands) == 1 {
		return cands[0], nil
	}
	var names []string
	for _, c := range cands {
		names = append(names, c.Slug)
	}
	return Station{}, names
}

// dayTypeFor clasifica una fecha: feriado nacional (2026-2027) → domingo_festivo;
// si no, por día de la semana. Devuelve (tipoDia, nombreFestivo).
func (d *Data) dayTypeFor(t time.Time) (string, string) {
	if festivo, ok := d.Feriados[t.Format("2006-01-02")]; ok {
		return "domingo_festivo", festivo
	}
	switch t.Weekday() {
	case time.Saturday:
		return "sabado", ""
	case time.Sunday:
		return "domingo_festivo", ""
	default:
		return "laboral", ""
	}
}

func dayLabel(k string) string {
	switch k {
	case "laboral":
		return "lunes a viernes (laboral)"
	case "sabado":
		return "sábado"
	case "domingo_festivo":
		return "domingo y festivos"
	}
	return k
}

// frecuenciaActiva devuelve la frecuencia (minutos) aplicable en la estación/hora
func frecuenciaActiva(dir Direction, slug, nombre string, atMin int) (int, string) {
	for _, ov := range dir.Overrides {
		if ov.Estacion != slug {
			continue
		}
		desde, ok1 := parseHHMM(ov.Desde)
		hasta, ok2 := parseHHMM(ov.Hasta)
		if ok1 && ok2 && atMin >= desde && atMin <= hasta {
			return ov.FrecuenciaMin, fmt.Sprintf("%d min (ventana %s–%s desde %s)", ov.FrecuenciaMin, ov.Desde, ov.Hasta, nombre)
		}
	}
	if dir.Base == 0 {
		dir.Base = 12
	}
	return dir.Base, fmt.Sprintf("%d min (frecuencia base)", dir.Base)
}

func franjaTarifaria(franjas []Franja, atMin int) string {
	for _, f := range franjas {
		desde, ok1 := parseHHMM(f.Desde)
		hasta, ok2 := parseHHMM(f.Hasta)
		if ok1 && ok2 && atMin >= desde && atMin <= hasta {
			return f.Tipo
		}
	}
	return ""
}

// velMarcha y detEstacion exponen los parámetros de viaje con fallback
func (d Data) velMarcha() float64 {
	if d.Parametros.Viaje.VelocidadMovilKmH > 0 {
		return d.Parametros.Viaje.VelocidadMovilKmH
	}
	if d.Parametros.VelocidadKmH > 0 {
		return d.Parametros.VelocidadKmH
	}
	return 52
}

func (d Data) detEstacion() float64 {
	if d.Parametros.Viaje.DetencionSeg > 0 {
		return d.Parametros.Viaje.DetencionSeg
	}
	return 25
}

// viajeMinutos estima el tiempo de viaje entre dos estaciones: distancia a
// velocidad de marcha + detención por cada estación intermedia.
// Calibrado con datos reales del modo Viajando (El Sol→Limache = 24 min).
func (d *Data) viajeMinutos(from, to Station) int {
	vel := d.Parametros.Viaje.VelocidadMovilKmH
	if vel <= 0 {
		vel = d.Parametros.VelocidadKmH // compatibilidad con datos antiguos
	}
	if vel <= 0 {
		vel = 52
	}
	det := d.Parametros.Viaje.DetencionSeg
	if det <= 0 {
		det = 25
	}
	dist := math.Abs(from.KmDesdePuerto - to.KmDesdePuerto)
	if dist <= 0 {
		return 0
	}
	paradas := int(math.Abs(float64(from.APIID-to.APIID))) - 1
	if paradas < 0 {
		paradas = 0
	}
	total := dist/vel*60 + float64(paradas)*det/60
	return int(math.Round(total))
}

// tarifaPara resuelve la tarifa para un perfil: 1) par exacto capturado
// (cualquier perfil); 2) matriz de zonas × ratio del perfil (ratios capturados:
// estudiante 33%, adulto mayor 50%, discapacidad 50%, convenio 75%).
func (d *Data) tarifaPara(from, to Station, perfilSlug, franja string) *TarifaInfo {
	info := &TarifaInfo{Perfil: perfilSlug, Origen: from.Nombre, Destino: to.Nombre}

	// 1) tarifa exacta capturada para este perfil (salvo en modo --formula)
	var alt *Tarifa
	if !d.ForzarFormula {
		for i := range d.Tarifas {
			t := &d.Tarifas[i]
			tPerfil := t.Perfil
			if tPerfil == "" {
				// compatibilidad con datos antiguos: derivar slug del id
				tPerfil = d.slugPerfil(t.Pasajero)
			}
			if tPerfil != perfilSlug {
				continue
			}
			if t.Origen == from.Nombre && t.Destino == to.Nombre {
				if t.Tipo == franja {
					info.Tipo = t.Tipo
					info.CLP = t.CLP
					info.Fuente = "capturada"
					return info
				}
				alt = t
			}
		}
		if alt != nil {
			info.Tipo = alt.Tipo
			info.CLP = alt.CLP
			info.Fuente = "capturada (otra franja: " + alt.Tipo + ")"
			return info
		}
	}

	// 2) fórmula inferida y validada contra todas las capturas
	//    (mitmproxy + viaje real + --sync; misma zona → base + valorMismaZona):
	//    round( (base + Σ valorZona de zonas atravesadas) × ratioPerfil )
	if fi := d.tarifaFormula(from, to, perfilSlug, franja); fi != nil {
		return fi
	}

	// 3) matriz de zonas (compatibilidad con datos sin fórmula)
	zFrom, zTo := d.zonaDe(from.APIID), d.zonaDe(to.APIID)
	if zFrom != "" && zTo != "" {
		if c, ok := d.ModeloTarifario.Matriz[zFrom+"->"+zTo]; ok {
			base := c.Punta
			if franja == "fuera_de_punta" {
				base = c.FueraDePunta
			}
			ratio := 1.0
			if perfilSlug != "normal" {
				if r, ok := d.ModeloTarifario.RatiosPerfil[perfilSlug]; ok {
					ratio = r
				}
			}
			info.Tipo = franja
			info.CLP = int(math.Round(float64(base) * ratio))
			if perfilSlug == "normal" {
				info.Fuente = "matriz_zonas (" + zFrom + "->" + zTo + ": " + c.Fuente + ")"
			} else {
				info.Fuente = fmt.Sprintf("matriz_zonas × ratio %.0f%% (%s)", ratio*100, perfilSlug)
			}
			return info
		}
	}
	return nil
}

// zonasAtravesadas devuelve las letras de zona entre origen y destino (inclusive)
func (d *Data) zonasAtravesadas(from, to Station) []string {
	z1, z2 := d.zonaDe(from.APIID), d.zonaDe(to.APIID)
	if z1 == "" || z2 == "" {
		return nil
	}
	orden := make([]string, 0, len(d.ModeloTarifario.Zonas))
	for z := range d.ModeloTarifario.Zonas {
		orden = append(orden, z)
	}
	sort.Strings(orden)
	i, j := indexOf(orden, z1), indexOf(orden, z2)
	if i < 0 || j < 0 {
		return nil
	}
	if i > j {
		i, j = j, i
	}
	return orden[i : j+1]
}

func indexOf(xs []string, v string) int {
	for i, x := range xs {
		if x == v {
			return i
		}
	}
	return -1
}

// tarifaFormula calcula la tarifa con la fórmula inferida de las capturas:
//
//	tarifa = round_half_up( (base + Σ valorZona de zonas atravesadas) × ratioPerfil )
//
// donde base es 250 en punta / 150 fuera de punta (suplemento punta fijo de
// 100). Tramos dentro de una MISMA zona cobran base + valorMismaZona ($360),
// regla confirmada por --sync (B↔B real = $610/$510). Validada contra todas
// las tarifas capturadas (mitmproxy + viaje real + sync). Para recalibrar
// todo el escalafón basta con aumentar basePunta/baseFueraDePunta en merval.json.
func (d *Data) tarifaFormula(from, to Station, perfilSlug, franja string) *TarifaInfo {
	f := d.ModeloTarifario.Formula
	if f.BasePunta == 0 || len(f.ValorZona) == 0 {
		return nil
	}
	base := f.BasePunta
	if franja == "fuera_de_punta" {
		base = f.BaseFueraDePunta
	}
	zs := d.zonasAtravesadas(from, to)
	if zs == nil {
		return nil
	}
	total := base
	ruta := ""
	if len(zs) == 1 && f.ValorMismaZona > 0 {
		total += f.ValorMismaZona
		ruta = zs[0] + " (misma zona)"
	} else {
		for _, z := range zs {
			total += f.ValorZona[z]
			ruta += z
		}
	}
	ratio := 1.0
	if perfilSlug != "normal" {
		if r, ok := d.ModeloTarifario.RatiosPerfil[perfilSlug]; ok {
			ratio = r
		}
	}
	info := &TarifaInfo{
		Perfil:  perfilSlug,
		Origen:  from.Nombre,
		Destino: to.Nombre,
		Tipo:    franja,
		CLP:     int(math.Round(float64(total) * ratio)), // round-half-up
	}
	if perfilSlug == "normal" {
		info.Fuente = fmt.Sprintf("formula (base $%d + zonas %s)", base, ruta)
	} else {
		info.Fuente = fmt.Sprintf("formula (base $%d + zonas %s) × %.0f%%", base, ruta, ratio*100)
	}
	return info
}

// slugPerfil mapea el id de pasajero al slug de perfil
func (d *Data) slugPerfil(id int) string {
	for _, p := range d.Perfiles {
		if p.ID == id {
			return p.Slug
		}
	}
	return ""
}

// zonaDe devuelve la zona tarifaria (A/B/C) de una estación por su apiId
func (d *Data) zonaDe(apiID int) string {
	for letra, z := range d.ModeloTarifario.Zonas {
		for _, id := range z.ApiIDs {
			if id == apiID {
				return letra
			}
		}
	}
	return ""
}

// runGPS implementa el modo --gps: desde una estación (--from) hasta una
// coordenada de destino, comparando a pie / vehículo / metrotren.
func runGPS(data Data, fromQ, gpsQ, atQ, fechaQ, diaQ, perfilQ string, asJSON bool, md markdownFlag) {
	parts := strings.Split(gpsQ, ",")
	if len(parts) != 2 {
		fail("--gps debe ser \"lat,lng\" (ej: -33.0400,-71.4300)")
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lng, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil || lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		fail("--gps debe ser \"lat,lng\" con valores válidos (ej: -33.0400,-71.4300)")
	}

	stFrom, sug := data.resolve(fromQ)
	if stFrom.APIID == 0 {
		fail("estación de origen no reconocida: %q %s", fromQ, suggest(sug))
	}
	stBaja, distBajaRecta := data.nearestStation(lat, lng)

	// fecha, hora y tipo de día
	now := time.Now()
	fechaConsulta := now
	if fechaQ != "" {
		t, err := time.Parse("2006-01-02", fechaQ)
		if err != nil {
			fail("--date debe tener formato YYYY-MM-DD (ej: 2026-12-25)")
		}
		fechaConsulta = t
	}
	tipoDia, festivo := data.dayTypeFor(fechaConsulta)
	if diaQ != "" {
		switch diaQ {
		case "laboral", "sabado", "domingo_festivo":
			tipoDia = diaQ
			festivo = ""
		default:
			fail("--dia debe ser laboral | sabado | domingo_festivo")
		}
	}
	atMin := now.Hour()*60 + now.Minute()
	horaConsulta := now.Format("15:04")
	if atQ != "" {
		v, ok := parseHHMM(atQ)
		if !ok {
			fail("--at debe tener formato HH:MM (ej: 07:15)")
		}
		atMin = v
		horaConsulta = atQ
	}

	// parámetros con defaults defensivos
	camKmH := data.Parametros.CaminataKmH
	if camKmH <= 0 {
		camKmH = 4.8
	}
	fPie := data.Parametros.FactorRutaPie
	if fPie <= 0 {
		fPie = 1.3
	}
	fVeh := data.Parametros.FactorRutaVehiculo
	if fVeh <= 0 {
		fVeh = 1.4
	}

	// modos directos: estación de origen → coordenada
	rectaOrigenDestino := haversineKm(stFrom.Lat, stFrom.Lng, lat, lng)
	distPie := rectaOrigenDestino * fPie
	distVeh := rectaOrigenDestino * fVeh
	aPieMin := int(math.Round(distPie / camKmH * 60))
	velVeh := data.Parametros.velVehiculoKmH(distVeh)
	vehMin := int(math.Round(distVeh / velVeh * 60))

	// metrotren: tren hasta la estación de bajada + caminata al destino
	mt := ModoTren{Disponible: true}
	caminataKm := distBajaRecta * fPie
	mt.CaminataKm = math.Round(caminataKm*10) / 10
	mt.CaminataMin = int(math.Round(caminataKm / camKmH * 60))

	var notas []string
	mismoOrigen := stBaja.APIID == stFrom.APIID
	if mismoOrigen {
		mt.Nota = "la estación de origen ya es la más cercana al destino: solo caminata final"
		mt.TiempoTotalMin = mt.CaminataMin
		notas = append(notas, mt.Nota)
	} else {
		dirKey := "hacia_puerto"
		if stBaja.APIID > stFrom.APIID {
			dirKey = "hacia_limache"
		}
		dir := data.Horarios[tipoDia][dirKey]
		freq, _ := frecuenciaActiva(dir, stFrom.Slug, stFrom.Nombre, atMin)
		primer, _ := parseHHMM(dir.Primer)
		ultimo, _ := parseHHMM(dir.Ultimo)
		tren := data.viajeMinutos(stFrom, stBaja)
		mt.TrenMin = tren

		switch {
		case atMin < primer:
			mt.EsperaMin = primer - atMin
			mt.ProximoTren = dir.Primer
			mt.LlegadaTren = fmtMin(primer + tren)
			notas = append(notas, fmt.Sprintf("el servicio aún no inicia a esta hora; primer tren %s (frecuencia %d min)", dir.Primer, freq))
		case atMin > ultimo:
			mt.Disponible = false
			mt.Nota = fmt.Sprintf("sin servicio de tren a esta hora (último %s)", dir.Ultimo)
			notas = append(notas, mt.Nota)
		default:
			t := primer
			encontrado := false
			for t <= ultimo {
				if t >= atMin {
					mt.EsperaMin = t - atMin
					mt.ProximoTren = fmtMin(t)
					mt.LlegadaTren = fmtMin(t + tren)
					encontrado = true
					break
				}
				t += freq
			}
			if !encontrado {
				mt.Disponible = false
				mt.Nota = "sin más trenes hoy hacia el destino"
			}
		}
		if mt.Disponible {
			mt.TiempoTotalMin = mt.EsperaMin + mt.TrenMin + mt.CaminataMin
		}
	}

	// tarifas del tramo de tren (tabla por perfil, igual que el flujo principal)
	franja := franjaTarifaria(data.Franjas, atMin)
	if franja == "" {
		franja = "sin_franja"
	}
	var perfilesMostrar []Perfil
	if perfilQ != "" {
		for _, p := range data.Perfiles {
			if p.Slug == perfilQ {
				perfilesMostrar = append(perfilesMostrar, p)
			}
		}
	} else {
		perfilesMostrar = data.Perfiles
	}
	var tarifas []*TarifaInfo
	for _, p := range perfilesMostrar {
		t := data.tarifaPara(stFrom, stBaja, p.Slug, franja)
		if t == nil {
			t = &TarifaInfo{Perfil: p.Slug, Origen: stFrom.Nombre, Destino: stBaja.Nombre, Tipo: franja, Fuente: "sin_datos_capturados"}
		}
		tarifas = append(tarifas, t)
	}

	notas = append(notas, fmt.Sprintf("a pie: %.1f km de recorrido a %.1f km/h promedio", distPie, camKmH))
	notas = append(notas, fmt.Sprintf("vehículo: %.1f km de recorrido a ~%.0f km/h promedio urbano alcanzable (semáforos, cruces, congestión; crece con la distancia)", distVeh, velVeh))
	notas = append(notas, fmt.Sprintf("metrotren: espera + tren (marcha %.0f km/h + detenciones por estación) + caminata final de %.1f km", data.velMarcha(), mt.CaminataKm))
	notas = append(notas, "distancias rectas (haversine) × factor de ruta; todas las cifras son estimaciones ajustables en merval.json")

	res := ResultGPS{
		Linea:                  data.Linea.Nombre,
		Desde:                  stFrom.Nombre,
		DestinoGPS:             GPSPoint{lat, lng},
		EstacionBajada:         stBaja.Nombre,
		DistanciaRectaBajadaKm: math.Round(distBajaRecta*100) / 100,
		TipoDia:                tipoDia,
		Festivo:                festivo,
		FechaConsulta:          fechaConsulta.Format("2006-01-02"),
		HoraConsulta:           horaConsulta,
		Perfil:                 perfilQ,
		Tarifas:                tarifas,
		Notas:                  notas,
	}
	res.Modos.APie = ModoRuta{math.Round(distPie*10) / 10, aPieMin}
	res.Modos.Vehiculo = ModoRuta{math.Round(distVeh*10) / 10, vehMin}
	res.Modos.Metrotren = mt

	emitGPS(res, md, asJSON, "merval-gps-"+stFrom.Slug+".md")
}

func suggest(cands []string) string {
	if len(cands) == 0 {
		return ""
	}
	return "¿quisiste decir: " + strings.Join(cands, ", ") + "?"
}

func fail(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "ERROR: "+format+"\n", args...)
	os.Exit(1)
}

// ---------- modos GPS ----------

type GPSPoint struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type ModoRuta struct {
	DistanciaKm float64 `json:"distancia_km"`
	TiempoMin   int     `json:"tiempo_min"`
}

type ModoTren struct {
	Disponible     bool    `json:"disponible"`
	EsperaMin      int     `json:"espera_min,omitempty"`
	TrenMin        int     `json:"tren_min,omitempty"`
	ProximoTren    string  `json:"proximo_tren,omitempty"`
	LlegadaTren    string  `json:"llegada_tren,omitempty"`
	CaminataMin    int     `json:"caminata_min"`
	CaminataKm     float64 `json:"caminata_km"`
	TiempoTotalMin int     `json:"tiempo_total_min,omitempty"`
	Nota           string  `json:"nota,omitempty"`
}

type ResultGPS struct {
	Linea                  string   `json:"linea"`
	Desde                  string   `json:"desde"`
	DestinoGPS             GPSPoint `json:"destino_gps"`
	EstacionBajada         string   `json:"estacion_bajada"`
	DistanciaRectaBajadaKm float64  `json:"distancia_recta_bajada_km"`
	TipoDia                string   `json:"tipo_dia"`
	Festivo                string   `json:"festivo,omitempty"`
	FechaConsulta          string   `json:"fecha_consulta"`
	HoraConsulta           string   `json:"hora_consulta"`
	Perfil                 string   `json:"perfil"`
	Modos                  struct {
		APie      ModoRuta `json:"a_pie"`
		Vehiculo  ModoRuta `json:"vehiculo"`
		Metrotren ModoTren `json:"metrotren"`
	} `json:"modos"`
	Tarifas []*TarifaInfo `json:"tarifas"`
	Notas   []string      `json:"notas"`
}

// haversineKm devuelve la distancia recta (km) entre dos coordenadas
func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const R = 6371.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLng := (lng2 - lng1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * R * math.Asin(math.Sqrt(a))
}

// nearestStation devuelve la estación más cercana a una coordenada y su distancia recta
func (d *Data) nearestStation(lat, lng float64) (Station, float64) {
	best := d.Estaciones[0]
	bestD := haversineKm(lat, lng, best.Lat, best.Lng)
	for _, s := range d.Estaciones[1:] {
		if dd := haversineKm(lat, lng, s.Lat, s.Lng); dd < bestD {
			best, bestD = s, dd
		}
	}
	return best, bestD
}

// ---------- presentación: terminal con colores y Markdown ----------

// useColor se desactiva con NO_COLOR o cuando stdout no es una terminal
var useColor = func() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}()

const (
	ansiReset   = "\033[0m"
	ansiBold    = "\033[1m"
	ansiDim     = "\033[2m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiBlue    = "\033[34m"
	ansiMagenta = "\033[35m"
	ansiCyan    = "\033[36m"
	ansiWhite   = "\033[97m"
)

func paint(color, s string) string {
	if !useColor {
		return s
	}
	return color + s + ansiReset
}

func line(n int) string { return paint(ansiDim, strings.Repeat("─", n)) }

// markdownFlag acepta --markdown (bool) o --markdown=ruta.md
type markdownFlag struct {
	set  bool
	path string
}

func (f *markdownFlag) String() string {
	if f.set && f.path == "" {
		return "true"
	}
	return f.path
}

func (f *markdownFlag) Set(v string) error {
	f.set = true
	if v != "true" && v != "" {
		f.path = v
	}
	return nil
}

func (f *markdownFlag) IsBoolFlag() bool { return true }

// etiquetaDisplay vuelve legible un identificador (adulto_mayor → adulto mayor)
func etiquetaDisplay(s string) string {
	return strings.ReplaceAll(s, "_", " ")
}

func fuenteCorta(f string) string {
	switch {
	case f == "capturada":
		return "capturada"
	case strings.HasPrefix(f, "capturada"):
		return "capturada (otra franja)"
	case strings.HasPrefix(f, "formula"):
		return "fórmula inferida"
	case strings.HasPrefix(f, "matriz_zonas"):
		return "matriz de zonas"
	case f == "sin_datos_capturados":
		return "sin datos"
	}
	return f
}

func franjaDe(r Result) string {
	if len(r.Tarifas) > 0 {
		return r.Tarifas[0].Tipo
	}
	return "-"
}

// renderPretty imprime la respuesta estándar en terminal con colores
func renderPretty(r Result) {
	const w = 58
	fmt.Println(paint(ansiCyan+ansiBold, "🚆 "+r.Linea))
	fmt.Println(line(w))
	fmt.Printf("  %s %s %s\n", paint(ansiBold+ansiWhite, r.Desde), paint(ansiDim, "→"), paint(ansiBold+ansiWhite, r.Hacia))
	dia := dayLabel(r.TipoDia)
	if r.Festivo != "" {
		dia += " · " + r.Festivo
	}
	fmt.Printf("  %s\n", paint(ansiDim, r.Direccion+" · "+dia))
	fmt.Printf("  %s\n", paint(ansiDim, r.FechaConsulta+" "+r.HoraConsulta))
	if r.DesdeGPS != nil && r.HaciaGPS != nil {
		fmt.Printf("  %s\n", paint(ansiBlue, fmt.Sprintf("📍 %.4f,%.4f → %.4f,%.4f",
			r.DesdeGPS.Lat, r.DesdeGPS.Lng, r.HaciaGPS.Lat, r.HaciaGPS.Lng)))
	}
	fmt.Println()
	fmt.Printf("  %s %s\n", paint(ansiBold, fmt.Sprintf("⏱ viaje ~%d min", r.ViajeMin)),
		paint(ansiDim, fmt.Sprintf("(%.1f km)", r.DistanciaKm)))
	fmt.Printf("  %s\n", paint(ansiYellow, "🚉 "+r.FrecuenciaDetalle))
	fmt.Println()
	if len(r.Salidas) > 0 {
		fmt.Printf("  %s   %s   %s\n", paint(ansiBold+ansiYellow, "SALIDA"), paint(ansiBold+ansiYellow, "FALTAN"), paint(ansiBold+ansiYellow, "LLEGADA ~"))
		for _, s := range r.Salidas {
			fmt.Printf("   %s   %s   %s\n",
				paint(ansiGreen+ansiBold, fmt.Sprintf("%-6s", s.Salida)),
				paint(ansiYellow, fmt.Sprintf("%-9s", enTexto(s.EnMin))),
				paint(ansiGreen, s.LlegadaEstimada))
		}
	} else {
		nota := "sin próximas salidas"
		for _, n := range r.Notas {
			if strings.Contains(n, "sin más salidas") || strings.Contains(n, "ya terminó") || strings.Contains(n, "aún no inicia") {
				nota = n
				break
			}
		}
		fmt.Printf("  %s\n", paint(ansiYellow, "⚠ "+nota))
	}
	fmt.Printf("  %s\n", paint(ansiDim, "servicio "+r.PrimerServicio+" – "+r.UltimoServicio))
	if len(r.Tarifas) > 0 {
		fmt.Println()
		fmt.Printf("  %s\n", paint(ansiBold+ansiMagenta, "🎫 Tarifas · franja "+etiquetaDisplay(franjaDe(r))))
		for _, t := range r.Tarifas {
			precio := "—"
			if t.CLP > 0 {
				precio = fmt.Sprintf("$%d", t.CLP)
			}
			fmt.Printf("   %s %s %s\n",
				paint(ansiWhite, fmt.Sprintf("%-13s", etiquetaDisplay(t.Perfil))),
				paint(ansiMagenta+ansiBold, fmt.Sprintf("%-10s", precio)),
				paint(ansiDim, fuenteCorta(t.Fuente)))
		}
	}
	fmt.Println()
	fmt.Printf("  %s\n", paint(ansiYellow, "⚠ estimaciones: frecuencias oficiales, no minutario exacto · notas completas con --json"))
	fmt.Println(line(w))
}

// renderPrettyGPS imprime el modo GPS en terminal con colores
func renderPrettyGPS(r ResultGPS) {
	const w = 58
	fmt.Println(paint(ansiCyan+ansiBold, "🚆 "+r.Linea))
	fmt.Println(line(w))
	fmt.Printf("  %s %s %s\n", paint(ansiBold+ansiWhite, r.Desde), paint(ansiDim, "→"),
		paint(ansiBlue, fmt.Sprintf("📍 %.4f,%.4f", r.DestinoGPS.Lat, r.DestinoGPS.Lng)))
	dia := dayLabel(r.TipoDia)
	if r.Festivo != "" {
		dia += " · " + r.Festivo
	}
	fmt.Printf("  %s\n", paint(ansiDim, dia))
	fmt.Printf("  %s\n", paint(ansiDim, r.FechaConsulta+" "+r.HoraConsulta))
	fmt.Printf("  %s\n", paint(ansiDim, fmt.Sprintf("bajada: %s (%.2f km recta del destino · ~%d min a pie)",
		r.EstacionBajada, r.DistanciaRectaBajadaKm, r.Modos.Metrotren.CaminataMin)))
	fmt.Println()
	fmt.Printf("  %s\n", paint(ansiBold+ansiYellow, "⏱ Tiempos estimados de llegada"))
	fmt.Printf("   %s %s%s\n", paint(ansiWhite, "🚶 a pie    "),
		paint(ansiGreen, fmt.Sprintf("~%d min", r.Modos.APie.TiempoMin)),
		paint(ansiDim, fmt.Sprintf("  (%.1f km)", r.Modos.APie.DistanciaKm)))
	fmt.Printf("   %s %s%s\n", paint(ansiWhite, "🚗 vehículo "),
		paint(ansiGreen, fmt.Sprintf("~%d min", r.Modos.Vehiculo.TiempoMin)),
		paint(ansiDim, fmt.Sprintf("  (%.1f km)", r.Modos.Vehiculo.DistanciaKm)))
	mt := r.Modos.Metrotren
	if mt.Disponible {
		desglose := fmt.Sprintf("  (espera %d + tren %d + caminata %d)", mt.EsperaMin, mt.TrenMin, mt.CaminataMin)
		if mt.TrenMin == 0 {
			desglose = fmt.Sprintf("  (solo caminata %d min)", mt.CaminataMin)
		}
		fmt.Printf("   %s %s%s\n", paint(ansiWhite, "🚆 metrotren"),
			paint(ansiGreen+ansiBold, fmt.Sprintf(" ~%d min", mt.TiempoTotalMin)),
			paint(ansiDim, desglose))
		if mt.ProximoTren != "" {
			fmt.Printf("   %s\n", paint(ansiGreen, fmt.Sprintf("      tren %s → %s: sale %s, llega ~%s",
				r.Desde, r.EstacionBajada, mt.ProximoTren, mt.LlegadaTren)))
		}
	} else {
		fmt.Printf("   %s %s\n", paint(ansiWhite, "🚆 metrotren"), paint(ansiYellow, "✗ "+mt.Nota))
	}
	if len(r.Tarifas) > 0 && r.Tarifas[0].Origen != r.Tarifas[0].Destino {
		fmt.Println()
		fmt.Printf("  %s\n", paint(ansiBold+ansiMagenta, "🎫 Tarifas "+r.Desde+" → "+r.EstacionBajada+" · franja "+etiquetaDisplay(r.Tarifas[0].Tipo)))
		for _, t := range r.Tarifas {
			precio := "—"
			if t.CLP > 0 {
				precio = fmt.Sprintf("$%d", t.CLP)
			}
			fmt.Printf("   %s %s %s\n",
				paint(ansiWhite, fmt.Sprintf("%-13s", etiquetaDisplay(t.Perfil))),
				paint(ansiMagenta+ansiBold, fmt.Sprintf("%-10s", precio)),
				paint(ansiDim, fuenteCorta(t.Fuente)))
		}
	}
	fmt.Println()
	fmt.Printf("  %s\n", paint(ansiYellow, "⚠ velocidades promedio alcanzables · distancias rectas × factor de ruta"))
	fmt.Println(line(w))
}

// renderMarkdown genera el informe Markdown de la respuesta estándar
func renderMarkdown(r Result) string {
	var b strings.Builder
	b.WriteString("# 🚆 " + r.Linea + "\n\n")
	b.WriteString(fmt.Sprintf("**%s → %s** · %s\n\n", r.Desde, r.Hacia, r.Direccion))
	dia := dayLabel(r.TipoDia)
	if r.Festivo != "" {
		dia += " · festivo: **" + r.Festivo + "**"
	}
	b.WriteString(dia + " · " + r.FechaConsulta + " " + r.HoraConsulta + "\n\n")
	if r.DesdeGPS != nil && r.HaciaGPS != nil {
		b.WriteString(fmt.Sprintf("📍 Origen: `%.4f,%.4f` · Destino: `%.4f,%.4f`\n\n",
			r.DesdeGPS.Lat, r.DesdeGPS.Lng, r.HaciaGPS.Lat, r.HaciaGPS.Lng))
	}
	b.WriteString(fmt.Sprintf("- **Viaje estimado:** ~%d min (%.1f km)\n", r.ViajeMin, r.DistanciaKm))
	b.WriteString(fmt.Sprintf("- **Frecuencia** en %s: %s\n", r.Desde, r.FrecuenciaDetalle))
	b.WriteString(fmt.Sprintf("- **Servicio:** %s – %s\n\n", r.PrimerServicio, r.UltimoServicio))
	if len(r.Salidas) > 0 {
		b.WriteString("## Próximas salidas estimadas\n\n")
		b.WriteString("| Salida | Faltan | Llegada estimada |\n|---:|---:|---:|\n")
		for _, s := range r.Salidas {
			b.WriteString(fmt.Sprintf("| %s | %s | ~%s |\n", s.Salida, enTexto(s.EnMin), s.LlegadaEstimada))
		}
		b.WriteString("\n")
	}
	if len(r.Tarifas) > 0 {
		b.WriteString("## Tarifas (franja " + etiquetaDisplay(franjaDe(r)) + ")\n\n")
		b.WriteString("| Perfil | Precio | Fuente |\n|---|---:|---|\n")
		for _, t := range r.Tarifas {
			precio := "—"
			if t.CLP > 0 {
				precio = "$" + strconv.Itoa(t.CLP) + " CLP"
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s |\n", etiquetaDisplay(t.Perfil), precio, fuenteCorta(t.Fuente)))
		}
		b.WriteString("\n")
	}
	b.WriteString("## Notas\n\n")
	for _, n := range r.Notas {
		b.WriteString("- " + n + "\n")
	}
	return b.String()
}

// renderMarkdownGPS genera el informe Markdown del modo GPS
func renderMarkdownGPS(r ResultGPS) string {
	var b strings.Builder
	b.WriteString("# 🚆 " + r.Linea + "\n\n")
	b.WriteString(fmt.Sprintf("**%s → 📍 %.4f,%.4f**\n\n", r.Desde, r.DestinoGPS.Lat, r.DestinoGPS.Lng))
	dia := dayLabel(r.TipoDia)
	if r.Festivo != "" {
		dia += " · festivo: **" + r.Festivo + "**"
	}
	b.WriteString(dia + " · " + r.FechaConsulta + " " + r.HoraConsulta + "\n\n")
	b.WriteString(fmt.Sprintf("**Estación de bajada:** %s (%.2f km recta del destino)\n\n", r.EstacionBajada, r.DistanciaRectaBajadaKm))
	b.WriteString("## Tiempos estimados de llegada\n\n")
	b.WriteString("| Modo | Tiempo | Detalle |\n|---|---:|---|\n")
	b.WriteString(fmt.Sprintf("| 🚶 A pie | ~%d min | %.1f km de recorrido |\n", r.Modos.APie.TiempoMin, r.Modos.APie.DistanciaKm))
	b.WriteString(fmt.Sprintf("| 🚗 Vehículo | ~%d min | %.1f km |\n", r.Modos.Vehiculo.TiempoMin, r.Modos.Vehiculo.DistanciaKm))
	mt := r.Modos.Metrotren
	if mt.Disponible {
		desglose := fmt.Sprintf("espera %d + tren %d + caminata %d", mt.EsperaMin, mt.TrenMin, mt.CaminataMin)
		if mt.TrenMin == 0 {
			desglose = fmt.Sprintf("solo caminata %d min", mt.CaminataMin)
		}
		b.WriteString(fmt.Sprintf("| 🚆 Metrotren | ~%d min | %s |\n", mt.TiempoTotalMin, desglose))
		if mt.ProximoTren != "" {
			b.WriteString(fmt.Sprintf("\nPróximo tren %s → %s: **sale %s, llega ~%s**.\n", r.Desde, r.EstacionBajada, mt.ProximoTren, mt.LlegadaTren))
		}
	} else {
		b.WriteString(fmt.Sprintf("| 🚆 Metrotren | — | %s |\n", mt.Nota))
	}
	if len(r.Tarifas) > 0 && r.Tarifas[0].Origen != r.Tarifas[0].Destino {
		b.WriteString("\n## Tarifas " + r.Desde + " → " + r.EstacionBajada + " (franja " + etiquetaDisplay(r.Tarifas[0].Tipo) + ")\n\n")
		b.WriteString("| Perfil | Precio | Fuente |\n|---|---:|---|\n")
		for _, t := range r.Tarifas {
			precio := "—"
			if t.CLP > 0 {
				precio = "$" + strconv.Itoa(t.CLP) + " CLP"
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s |\n", etiquetaDisplay(t.Perfil), precio, fuenteCorta(t.Fuente)))
		}
	}
	b.WriteString("\n## Notas\n\n")
	for _, n := range r.Notas {
		b.WriteString("- " + n + "\n")
	}
	return b.String()
}

func writeMarkdown(content, path string) {
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		fail("no se pudo escribir %s: %v", path, err)
	}
	fmt.Println(paint(ansiDim, "📄 Markdown guardado en "+path))
}

// emit decide la presentación de la respuesta estándar
func emit(r Result, md markdownFlag, asJSON bool, defaultName string) {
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
		writeMarkdown(renderMarkdown(r), path)
	default:
		renderPretty(r)
	}
}

// emitGPS decide la presentación del modo GPS
func emitGPS(r ResultGPS, md markdownFlag, asJSON bool, defaultName string) {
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
		writeMarkdown(renderMarkdownGPS(r), path)
	default:
		renderPrettyGPS(r)
	}
}

// ---------- panel HTML (merval --html) ----------

type panelEstacion struct {
	APIID         int           `json:"apiId"`
	Nombre        string        `json:"nombre"`
	Slug          string        `json:"slug"`
	Alias         []string      `json:"alias,omitempty"`
	Comuna        string        `json:"comuna"`
	KmDesdePuerto float64       `json:"kmDesdePuerto"`
	Lat           float64       `json:"lat"`
	Lng           float64       `json:"lng"`
	Direccion     string        `json:"direccion,omitempty"`
	Equipamiento  []Equipo      `json:"equipamiento,omitempty"`
	Combinaciones []Combinacion `json:"combinaciones,omitempty"`
	Entornos      []Entorno     `json:"entornos,omitempty"`
	Calles        []string      `json:"calles,omitempty"`
	Foto          string        `json:"foto,omitempty"`        // ruta relativa: fotos/<slug>.jpg
	FotoCredito   string        `json:"fotoCredito,omitempty"` // autor · licencia · origen
}

// fotoMeta es la entrada de src/fotos/fotos.json: atribución de cada foto de
// estación (CC de Wikimedia Commons o foto de place de Google Maps).
type fotoMeta struct {
	Archivo  string `json:"archivo"`
	Origen   string `json:"origen"`
	Titulo   string `json:"titulo"`
	Autor    string `json:"autor"`
	Licencia string `json:"licencia"`
}

// cargarFotos devuelve slug → metadatos de foto (vacío si no hay fotos.json).
func cargarFotos() map[string]fotoMeta {
	raw, err := fotosFS.ReadFile("fotos/fotos.json")
	if err != nil {
		return nil
	}
	var m map[string]fotoMeta
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// nonEmpty filtra cadenas vacías o con guion (usado para armar el crédito de foto)
func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" && x != "—" {
			out = append(out, x)
		}
	}
	return out
}

// panelJSON produce el subconjunto de datos que consume el dashboard
func (d *Data) panelJSON() []byte {
	fotos := cargarFotos()
	ests := make([]panelEstacion, 0, len(d.Estaciones))
	for _, e := range d.Estaciones {
		pe := panelEstacion{
			APIID: e.APIID, Nombre: e.Nombre, Slug: e.Slug, Alias: e.Alias,
			Comuna: e.Comuna, KmDesdePuerto: e.KmDesdePuerto, Lat: e.Lat, Lng: e.Lng,
			Direccion: e.Direccion, Equipamiento: e.Equipamiento, Combinaciones: e.Combinaciones,
			Entornos: e.Entornos, Calles: e.Calles,
		}
		// foto de la estación (embebida): solo si el archivo existe en el FS embebido
		if fm, ok := fotos[e.Slug]; ok {
			if _, err := fotosFS.Open("fotos/" + fm.Archivo); err == nil {
				pe.Foto = "fotos/" + fm.Archivo
				pe.FotoCredito = strings.Join(nonEmpty(fm.Autor, fm.Licencia, fm.Origen), " · ")
			}
		}
		ests = append(ests, pe)
	}
	sort.Slice(ests, func(i, j int) bool { return ests[i].APIID < ests[j].APIID })
	viaje := struct {
		VelocidadMovilKmH       float64 `json:"velocidadMovilKmH"`
		DetencionPorEstacionSeg float64 `json:"detencionPorEstacionSeg"`
	}{d.Parametros.Viaje.VelocidadMovilKmH, d.Parametros.Viaje.DetencionSeg}
	panel := map[string]interface{}{
		"linea": map[string]interface{}{
			"nombre":            d.Linea.Nombre,
			"servicio":          d.Linea.Servicio,
			"kilometros":        d.Linea.Km,
			"estacionesTotales": d.Linea.Estaciones,
			"descripcion":       d.Linea.Descripcion,
		},
		"estaciones":      ests,
		"horarios":        d.Horarios,
		"feriados":        d.Feriados,
		"franjas":         d.Franjas,
		"modeloTarifario": d.ModeloTarifario,
		"perfiles":        d.Perfiles,
		"conexiones":      d.Conexiones,
		"tarifas":         d.Tarifas,
		"viaje":           viaje,
		"aviso":           d.Meta.Aviso,
		"meta": map[string]string{
			"fuente":    d.Meta.Fuente,
			"version":   d.Meta.Version,
			"capturado": d.Meta.Capturado,
		},
	}
	b, err := json.Marshal(panel)
	if err != nil {
		fail("no se pudo serializar el panel: %v", err)
	}
	return b
}

// sitioDe devuelve la URL canónica del panel (meta.sitio de merval.json,
// con fallback al GitHub Pages del repo), siempre con slash final.
func sitioDe(d Data) string {
	s := d.Meta.Sitio
	if s == "" {
		s = "https://ninjascl.github.io/merval/"
	}
	if !strings.HasSuffix(s, "/") {
		s += "/"
	}
	return s
}

// generarPanelHTML escribe el dashboard autocontenido (merval --html) junto
// con sus assets PWA (manifest, service worker e íconos) en el mismo
// directorio: instalable, con datos y preferencias en local, usable offline.
func generarPanelHTML(d Data, path string) {
	if path == "" {
		path = "merval.html"
	}
	raw := d.panelJSON()
	html := strings.Replace(panelTemplate, "__DATA__", string(raw), 1)
	html = strings.ReplaceAll(html, "__SITEURL__", sitioDe(d))
	// valoración de la app (JSON-LD aggregateRating): sin datos reales se omite
	if v := d.Meta.Valoracion; v.Valor > 0 {
		html = strings.ReplaceAll(html, "__RATING__", strconv.FormatFloat(v.Valor, 'f', -1, 64))
		html = strings.ReplaceAll(html, "__RATINGCOUNT__", strconv.Itoa(v.Votos))
	} else {
		html = strings.Replace(html, `,
      "aggregateRating": { "@type": "AggregateRating", "ratingValue": __RATING__, "ratingCount": __RATINGCOUNT__ }`, "", 1)
	}
	if err := os.WriteFile(path, []byte(html), 0644); err != nil {
		fail("no se pudo escribir %s: %v", path, err)
	}
	n := generarPWA(filepath.Dir(path), d, []byte(html))
	fmt.Println(paint(ansiDim, fmt.Sprintf("📄 panel HTML generado en %s (%.1f KB)", path, float64(len(html))/1024)))
	fmt.Println(paint(ansiDim, fmt.Sprintf("📱 PWA: %d archivos (manifest, service worker e íconos) en %s — instalable y usable sin conexión", n, filepath.Dir(path))))
}

// ---------- main ----------

// flagTomaValor indica si un flag recibe su valor como argumento separado
func flagTomaValor(nombre string) bool {
	switch nombre {
	case "from", "to", "at", "date", "dia", "perfil", "gps", "search":
		return true
	}
	return false
}

// reordenarArgv mueve los flags al inicio para permitir "merval sol --json":
// el paquete flag de Go detiene el parsing en el primer argumento posicional.
// Mantiene unido cada flag con su valor separado (--at 09:00).
func reordenarArgv(args []string) []string {
	var flags []string
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 1 && strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			nombre := strings.TrimLeft(a, "-")
			if !strings.Contains(a, "=") && flagTomaValor(nombre) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func main() {
	from := flag.String("from", "", "estación de origen (slug/alias, ej: elsol)")
	to := flag.String("to", "", "estación de destino (slug/alias, ej: puerto)")
	at := flag.String("at", "", "hora de consulta HH:MM (default: ahora)")
	fechaFlag := flag.String("date", "", "fecha de consulta YYYY-MM-DD (default: hoy)")
	dia := flag.String("dia", "", "forzar tipo de día: laboral | sabado | domingo_festivo")
	perfil := flag.String("perfil", "", "perfil de pasajero (normal | estudiante | adulto_mayor); sin valor = tabla con todos los perfiles")
	stations := flag.Bool("stations", false, "listar estaciones")
	search := flag.String("search", "", "buscar estaciones por texto (nombre/comuna/dirección)")
	tramos := flag.Bool("tramos", false, "distancias entre estaciones consecutivas (m) y tiempo estimado por tramo")
	forzarFormula := flag.Bool("formula", false, "calcular todas las tarifas con la fórmula inferida (what-if: recalcula también las capturadas)")
	tarifas := flag.Bool("tarifas", false, "listar tarifas capturadas")
	info := flag.Bool("info", false, "información de la línea")
	gps := flag.String("gps", "", "coordenada de destino \"lat,lng\" (con --from): compara a pie / vehículo / metrotren")
	api := flag.Bool("api", false, "próximos trenes reales consultando directamente el RPC público de EFE (ms4, sin cuenta, caché local de 30 s): --api <estación> [--to destino]")
	asJSON := flag.Bool("json", false, "salida JSON (para LLMs/tooling)")
	var mdFlagValue markdownFlag
	flag.Var(&mdFlagValue, "markdown", "guardar la respuesta en un archivo Markdown (--markdown solo, o --markdown=ruta.md)")
	var htmlFlagValue markdownFlag
	flag.Var(&htmlFlagValue, "html", "generar el panel PWA: HTML autocontenido + manifest + service worker e íconos, instalable y usable offline (--html solo, o --html=ruta.html)")
	syncMode := flag.Bool("sync", false, "actualizar merval.json desde los servicios EFE en línea: franjas, próximos trenes reales por estación y tarifas por zona × perfil × franja")
	syncDelay := flag.Int("sync-delay", 400, "con --sync: pausa en ms entre consultas (mínimo 200; cortesía con los servidores)")
	syncFull := flag.Bool("sync-full", false, "con --sync: capturar los 420 tramos × 5 perfiles × 2 franjas (pesado; el modo normal deduplica por zonas)")
	syncDry := flag.Bool("sync-dry", false, "con --sync: solo planificar (sin consultas ni escritura)")
	flag.CommandLine.Parse(reordenarArgv(os.Args[1:]))

	data, dataPath := loadDataWithPath()
	data.ForzarFormula = *forzarFormula

	if *syncMode {
		runSync(&data, dataPath, *syncDelay, *syncFull, *syncDry, *asJSON)
		return
	}

	switch {
	case *info:
		printInfo(data, *asJSON)
		return
	case htmlFlagValue.set:
		generarPanelHTML(data, htmlFlagValue.path)
		return
	case *stations:
		printStations(data, *asJSON)
		return
	case *tramos:
		printTramos(data, *asJSON)
		return
	case *search != "":
		printSearch(data, *search, *asJSON)
		return
	case *tarifas:
		printTarifas(data, *asJSON)
		return
	}

	// modo --api: próximos trenes reales desde el servidor EFE (RPC público ms4,
	// sin autenticación, con caché local de 30 s como el puente web)
	if *api {
		if *gps != "" {
			fail("--api no combina con --gps")
		}
		if *at != "" || *fechaFlag != "" || *dia != "" {
			fail("--api consulta el servidor en tiempo real: no combina con --at/--date/--dia")
		}
		if rest := flag.Args(); len(rest) > 1 {
			fail("un solo argumento posicional (estación); el destino se indica con --to")
		} else if len(rest) == 1 {
			if *from != "" && *from != rest[0] {
				fail("origen duplicado: %q (posicional) y --from %q", rest[0], *from)
			}
			*from = rest[0]
		}
		if *from == "" {
			fail("--api requiere una estación (merval --api sol) o --from")
		}
		stEfe, sug := data.resolve(*from)
		if stEfe.APIID == 0 {
			fail("estación de origen no reconocida: %q %s", *from, suggest(sug))
		}
		var stTo Station
		if *to != "" {
			var sug2 []string
			stTo, sug2 = data.resolve(*to)
			if stTo.APIID == 0 {
				fail("estación de destino no reconocida: %q %s", *to, suggest(sug2))
			}
			if stTo.APIID == stEfe.APIID {
				fail("origen y destino son la misma estación (%s)", stEfe.Nombre)
			}
		}
		runReal(&data, stEfe, stTo, *asJSON, mdFlagValue)
		return
	}

	// modo GPS: --from <estación> --gps "lat,lng" (destino por coordenadas)
	if *gps != "" {
		if *to != "" {
			fail("--gps define el destino por coordenadas: no combinar con --to (usar --from)")
		}
		if *from == "" {
			fail("con --gps se requiere --from (estación de origen)")
		}
		runGPS(data, *from, *gps, *at, *fechaFlag, *dia, *perfil, *asJSON, mdFlagValue)
		return
	}

	// argumento posicional: merval sol ≡ merval --from sol
	if rest := flag.Args(); len(rest) > 1 {
		fail("un solo argumento posicional (estación de origen); el destino se indica con --to")
	} else if len(rest) == 1 {
		if *from != "" && *from != rest[0] {
			fail("origen duplicado: %q (posicional) y --from %q", rest[0], *from)
		}
		*from = rest[0]
	}

	if *from == "" {
		fmt.Fprintln(os.Stderr, "uso: merval <estación> [--to destino] [--at HH:MM] [--date YYYY-MM-DD] [--dia ...] [--perfil ...] [--json] [--markdown]")
		fmt.Fprintln(os.Stderr, "     sin --to muestra el próximo tren hacia Puerto y hacia Limache")
		fmt.Fprintln(os.Stderr, "     merval --api <estación> [--to destino]   próximos trenes reales desde el servidor EFE (caché 30 s)")
		fmt.Fprintln(os.Stderr, "     merval --stations | --search <texto> | --tarifas | --info")
		os.Exit(2)
	}

	// validar perfil (solo si se especificó; vacío = todos)
	if *perfil != "" {
		perfilOK := false
		for _, p := range data.Perfiles {
			if p.Slug == *perfil {
				perfilOK = true
				break
			}
		}
		if !perfilOK {
			var validos []string
			for _, p := range data.Perfiles {
				validos = append(validos, p.Slug)
			}
			fail("--perfil inválido: %q (válidos: %s)", *perfil, strings.Join(validos, ", "))
		}
	}

	stFrom, sug1 := data.resolve(*from)
	if stFrom.APIID == 0 {
		fail("estación de origen no reconocida: %q %s", *from, suggest(sug1))
	}

	now := time.Now()
	fechaConsulta := now
	if *fechaFlag != "" {
		t, err := time.Parse("2006-01-02", *fechaFlag)
		if err != nil {
			fail("--date debe tener formato YYYY-MM-DD (ej: 2026-12-25)")
		}
		fechaConsulta = t
	}
	tipoDia, festivo := data.dayTypeFor(fechaConsulta)
	if *dia != "" {
		switch *dia {
		case "laboral", "sabado", "domingo_festivo":
			tipoDia = *dia
		default:
			fail("--dia debe ser laboral | sabado | domingo_festivo")
		}
	}

	atMin := now.Hour()*60 + now.Minute()
	horaConsulta := now.Format("15:04")
	if *at != "" {
		v, ok := parseHHMM(*at)
		if !ok {
			fail("--at debe tener formato HH:MM (ej: 07:15)")
		}
		atMin = v
		horaConsulta = *at
	}

	if *to == "" {
		// modo ambas direcciones: próximo tren hacia Puerto y hacia Limache
		stPuerto, _ := data.resolve("puerto")
		stLimache, _ := data.resolve("limache")
		b := BothResult{
			Linea:         data.Linea.Nombre,
			Desde:         stFrom.Nombre,
			DesdeGPS:      &GPSPoint{stFrom.Lat, stFrom.Lng},
			Direccion:     stFrom.Direccion,
			Equipamiento:  stFrom.Equipamiento,
			Combinaciones: stFrom.Combinaciones,
			Entornos:      stFrom.Entornos,
			Calles:        stFrom.Calles,
			TipoDia:       tipoDia,
			Festivo:       festivo,
			FechaConsulta: fechaConsulta.Format("2006-01-02"),
			HoraConsulta:  horaConsulta,
			Perfil:        *perfil,
		}
		if stFrom.APIID != stPuerto.APIID {
			r := data.queryDirection(stFrom, stPuerto, tipoDia, festivo, fechaConsulta, horaConsulta, atMin, *perfil)
			b.HaciaPuerto = &r
		}
		if stFrom.APIID != stLimache.APIID {
			r := data.queryDirection(stFrom, stLimache, tipoDia, festivo, fechaConsulta, horaConsulta, atMin, *perfil)
			b.HaciaLimache = &r
		}
		if b.HaciaPuerto != nil {
			b.Notas = b.HaciaPuerto.Notas
		} else if b.HaciaLimache != nil {
			b.Notas = b.HaciaLimache.Notas
		}
		emitBoth(b, mdFlagValue, *asJSON, "merval-"+stFrom.Slug+".md")
		return
	}

	stTo, sug2 := data.resolve(*to)
	if stTo.APIID == 0 {
		fail("estación de destino no reconocida: %q %s", *to, suggest(sug2))
	}
	if stFrom.APIID == stTo.APIID {
		fail("origen y destino son la misma estación (%s)", stFrom.Nombre)
	}

	res := data.queryDirection(stFrom, stTo, tipoDia, festivo, fechaConsulta, horaConsulta, atMin, *perfil)
	emit(res, mdFlagValue, *asJSON, "merval-"+stFrom.Slug+"-"+stTo.Slug+".md")
}

// queryDirection construye la respuesta completa de un tramo estación→estación
// con el contexto temporal ya resuelto (lo usan el modo tramo y el modo ambas-direcciones).
func (d *Data) queryDirection(stFrom, stTo Station, tipoDia, festivo string, fechaConsulta time.Time, horaConsulta string, atMin int, perfilQ string) Result {
	dirKey := "hacia_puerto"
	if stTo.APIID > stFrom.APIID {
		dirKey = "hacia_limache"
	}
	dir := d.Horarios[tipoDia][dirKey]

	freq, freqDetalle := frecuenciaActiva(dir, stFrom.Slug, stFrom.Nombre, atMin)
	primer, _ := parseHHMM(dir.Primer)
	ultimo, _ := parseHHMM(dir.Ultimo)
	viaje := d.viajeMinutos(stFrom, stTo)
	distKm := math.Abs(stFrom.KmDesdePuerto - stTo.KmDesdePuerto)

	var notas []string
	var salidas []Salida
	switch {
	case atMin < primer:
		salidas = append(salidas, Salida{dir.Primer, primer - atMin, fmtMin(primer + viaje), viaje})
		notas = append(notas, fmt.Sprintf("el servicio aún no inicia a esta hora; primer servicio %s", dir.Primer))
	case atMin > ultimo:
		notas = append(notas, fmt.Sprintf("el servicio ya terminó a esta hora; último servicio %s", dir.Ultimo))
	default:
		t := primer
		for t <= ultimo {
			if t >= atMin {
				salidas = append(salidas, Salida{fmtMin(t), t - atMin, fmtMin(t + viaje), viaje})
				if len(salidas) == 3 {
					break
				}
			}
			t += freq
		}
		if len(salidas) == 0 {
			notas = append(notas, fmt.Sprintf("sin más salidas hoy; último servicio %s", dir.Ultimo))
		}
	}

	franja := franjaTarifaria(d.Franjas, atMin)
	if franja == "" {
		franja = "sin_franja"
	}

	var perfilesMostrar []Perfil
	if perfilQ != "" {
		for _, p := range d.Perfiles {
			if p.Slug == perfilQ {
				perfilesMostrar = append(perfilesMostrar, p)
			}
		}
	} else {
		perfilesMostrar = d.Perfiles
	}
	var tarifas []*TarifaInfo
	for _, p := range perfilesMostrar {
		t := d.tarifaPara(stFrom, stTo, p.Slug, franja)
		if t == nil {
			t = &TarifaInfo{Perfil: p.Slug, Origen: stFrom.Nombre, Destino: stTo.Nombre, Tipo: franja, Fuente: "sin_datos_capturados"}
		}
		tarifas = append(tarifas, t)
		if strings.HasPrefix(t.Fuente, "formula") || strings.HasPrefix(t.Fuente, "matriz_zonas") {
			notas = append(notas, "tarifa del perfil "+etiquetaDisplay(p.Slug)+" estimada por la fórmula inferida (tramo sin captura exacta)")
		}
	}
	if perfilQ == "" && len(d.Perfiles) > 1 {
		notas = append(notas, "perfiles con tarifas capturadas y ratios reales: normal, estudiante (33%), adulto mayor (50%), discapacidad (50%), convenio (75%)")
	}

	notas = append(notas, "salidas y llegadas estimadas desde la frecuencia oficial (no minutario exacto)")
	paradasViaje := int(math.Abs(float64(stFrom.APIID-stTo.APIID))) - 1
	if paradasViaje < 0 {
		paradasViaje = 0
	}
	notas = append(notas, fmt.Sprintf("tiempo de viaje estimado: %.1f km a %.0f km/h de marcha + %d detenciones (~%.0f s c/u) — calibrado con datos reales del modo Viajando",
		distKm, d.velMarcha(), paradasViaje, d.detEstacion()))
	if len(dir.Reglas) > 0 {
		notas = append(notas, "reglas oficiales de frecuencia: "+strings.Join(dir.Reglas, "; "))
	}
	if len(d.Feriados) > 0 {
		notas = append(notas, "feriados nacionales chilenos 2026-2027 incluidos en la detección automática; fuera de ese rango usar --dia")
	} else {
		notas = append(notas, "festivos chilenos no considerados en la detección automática de día")
	}
	if festivo != "" && fechaConsulta.Weekday() == time.Saturday {
		notas = append(notas, "el "+fechaConsulta.Format("2006-01-02")+" es sábado y festivo ("+festivo+"): se aplica el horario de domingo y festivos")
	}

	return Result{
		Linea:             d.Linea.Nombre,
		Desde:             stFrom.Nombre,
		DesdeGPS:          &GPSPoint{stFrom.Lat, stFrom.Lng},
		Hacia:             stTo.Nombre,
		HaciaGPS:          &GPSPoint{stTo.Lat, stTo.Lng},
		Direccion:         strings.ReplaceAll(dirKey, "_", " "),
		TipoDia:           tipoDia,
		Festivo:           festivo,
		FechaConsulta:     fechaConsulta.Format("2006-01-02"),
		HoraConsulta:      horaConsulta,
		FrecuenciaMin:     freq,
		FrecuenciaDetalle: freqDetalle,
		PrimerServicio:    dir.Primer,
		UltimoServicio:    dir.Ultimo,
		DistanciaKm:       distKm,
		ViajeMin:          viaje,
		Salidas:           salidas,
		Perfil:            perfilQ,
		Tarifas:           tarifas,
		Notas:             notas,
	}
}

// ---------- modo ambas direcciones (merval <estación> sin --to) ----------

type BothResult struct {
	Linea         string        `json:"linea"`
	Desde         string        `json:"desde"`
	DesdeGPS      *GPSPoint     `json:"desde_gps,omitempty"`
	Direccion     string        `json:"direccion,omitempty"`
	Equipamiento  []Equipo      `json:"equipamiento,omitempty"`
	Combinaciones []Combinacion `json:"combinaciones,omitempty"`
	Entornos      []Entorno     `json:"entornos,omitempty"`
	Calles        []string      `json:"calles,omitempty"`
	TipoDia       string        `json:"tipo_dia"`
	Festivo       string        `json:"festivo,omitempty"`
	FechaConsulta string        `json:"fecha_consulta"`
	HoraConsulta  string        `json:"hora_consulta"`
	Perfil        string        `json:"perfil"`
	HaciaPuerto   *Result       `json:"hacia_puerto,omitempty"`
	HaciaLimache  *Result       `json:"hacia_limache,omitempty"`
	Notas         []string      `json:"notas"`
}

func renderBothPretty(b BothResult) {
	const w = 58
	fmt.Println(paint(ansiCyan+ansiBold, "🚆 "+b.Linea))
	fmt.Println(line(w))
	fmt.Printf("  %s\n", paint(ansiBold+ansiWhite, "Estación: "+b.Desde))
	dia := dayLabel(b.TipoDia)
	if b.Festivo != "" {
		dia += " · " + b.Festivo
	}
	fmt.Printf("  %s\n", paint(ansiDim, dia))
	fmt.Printf("  %s\n", paint(ansiDim, b.FechaConsulta+" "+b.HoraConsulta))
	if b.DesdeGPS != nil {
		fmt.Printf("  %s\n", paint(ansiBlue, fmt.Sprintf("📍 %.4f,%.4f", b.DesdeGPS.Lat, b.DesdeGPS.Lng)))
	}
	if b.Direccion != "" {
		fmt.Printf("  %s\n", paint(ansiDim, "🚏 "+b.Direccion))
	}
	if len(b.Calles) > 0 {
		fmt.Printf("  %s\n", paint(ansiDim, "🛣️ "+strings.Join(b.Calles, " · ")))
	}
	if len(b.Equipamiento) > 0 {
		var partes []string
		for _, eq := range b.Equipamiento {
			if ic := iconoEquipo(eq.Nombre); ic != "" {
				partes = append(partes, ic+" "+eq.Nombre)
			} else {
				partes = append(partes, eq.Nombre)
			}
		}
		fmt.Printf("  %s\n", strings.Join(partes, " · "))
	}
	if len(b.Entornos) > 0 {
		fmt.Printf("  %s\n", paint(ansiDim, "🗺️ "+resumenEntornos(b.Entornos)))
	}
	for _, c := range b.Combinaciones {
		fmt.Printf("  %s\n", paint(ansiDim, iconoCombinacion(c.Tipo)+" "+c.Tipo+": "+c.Descripcion))
	}
	previo := false
	for _, r := range []*Result{b.HaciaPuerto, b.HaciaLimache} {
		if r == nil {
			continue
		}
		if previo {
			fmt.Println()
			fmt.Println(paint(ansiDim, "  "+strings.Repeat("─", 40)))
			fmt.Println()
		} else {
			fmt.Println()
		}
		previo = true
		flecha := "⬇️"
		if r.Direccion == "hacia limache" {
			flecha = "⬆️"
		}
		fmt.Printf("  %s  %s\n", paint(ansiBold+ansiYellow, flecha+"   "+strings.ToUpper(r.Direccion)), paint(ansiDim, "· "+r.FrecuenciaDetalle))
		if len(r.Salidas) > 0 {
			for _, s := range r.Salidas {
				fmt.Printf("   %s %s %s %s\n",
					paint(ansiGreen+ansiBold, fmt.Sprintf("%-6s", s.Salida)),
					paint(ansiYellow, fmt.Sprintf("(%s)", enTexto(s.EnMin))),
					paint(ansiDim, "→"),
					paint(ansiGreen, fmt.Sprintf("%s ~%s", r.Hacia, s.LlegadaEstimada)))
			}
		} else {
			nota := "sin próximas salidas"
			for _, n := range r.Notas {
				if strings.Contains(n, "sin más salidas") || strings.Contains(n, "ya terminó") || strings.Contains(n, "aún no inicia") {
					nota = n
					break
				}
			}
			fmt.Printf("   %s\n", paint(ansiYellow, "⚠ "+nota))
		}
		fmt.Printf("   %s\n", paint(ansiDim, fmt.Sprintf("servicio %s – %s · viaje a %s ~%d min", r.PrimerServicio, r.UltimoServicio, r.Hacia, r.ViajeMin)))
		if len(r.Tarifas) > 0 {
			var partes []string
			for _, t := range r.Tarifas {
				precio := "—"
				if t.CLP > 0 {
					precio = fmt.Sprintf("$%d", t.CLP)
				}
				partes = append(partes, etiquetaDisplay(t.Perfil)+" "+precio)
			}
			fmt.Printf("   %s\n", paint(ansiMagenta, "🎫 "+strings.Join(partes, " · ")))
		}
	}
	fmt.Println()
	fmt.Printf("  %s\n", paint(ansiYellow, "⚠ estimaciones: frecuencias oficiales, no minutario exacto · notas completas con --json"))
	fmt.Println(line(w))
}

func renderBothMarkdown(b BothResult) string {
	var sb strings.Builder
	sb.WriteString("# 🚆 " + b.Linea + "\n\n")
	sb.WriteString("**Estación: " + b.Desde + "**\n\n")
	dia := dayLabel(b.TipoDia)
	if b.Festivo != "" {
		dia += " · festivo: **" + b.Festivo + "**"
	}
	sb.WriteString(dia + " · " + b.FechaConsulta + " " + b.HoraConsulta + "\n\n")
	if b.DesdeGPS != nil {
		sb.WriteString(fmt.Sprintf("📍 `%.4f,%.4f`\n\n", b.DesdeGPS.Lat, b.DesdeGPS.Lng))
	}
	if b.Direccion != "" {
		sb.WriteString("🚏 Dirección: " + b.Direccion + "\n\n")
	}
	if len(b.Calles) > 0 {
		sb.WriteString("🛣️ Calles colindantes: " + strings.Join(b.Calles, " · ") + "\n\n")
	}
	if len(b.Equipamiento) > 0 {
		var partes []string
		for _, eq := range b.Equipamiento {
			if ic := iconoEquipo(eq.Nombre); ic != "" {
				partes = append(partes, ic+" "+eq.Nombre)
			} else {
				partes = append(partes, eq.Nombre)
			}
		}
		sb.WriteString("Equipamiento: " + strings.Join(partes, " · ") + "\n\n")
	}
	if len(b.Entornos) > 0 {
		sb.WriteString("🗺️ Entornos: " + resumenEntornos(b.Entornos) + "\n\n")
	}
	for _, c := range b.Combinaciones {
		sb.WriteString(iconoCombinacion(c.Tipo) + " **" + c.Tipo + ":** " + c.Descripcion + "\n\n")
	}
	for _, r := range []*Result{b.HaciaPuerto, b.HaciaLimache} {
		if r == nil {
			continue
		}
		sb.WriteString("## " + strings.ToUpper(r.Direccion) + "\n\n")
		sb.WriteString(fmt.Sprintf("- **Frecuencia:** %s\n", r.FrecuenciaDetalle))
		sb.WriteString(fmt.Sprintf("- **Servicio:** %s – %s\n", r.PrimerServicio, r.UltimoServicio))
		sb.WriteString(fmt.Sprintf("- **Viaje hasta %s:** ~%d min (%.1f km)\n\n", r.Hacia, r.ViajeMin, r.DistanciaKm))
		if len(r.Salidas) > 0 {
			sb.WriteString("| Salida | Faltan | Llegada a " + r.Hacia + " |\n|---:|---:|---:|\n")
			for _, s := range r.Salidas {
				sb.WriteString(fmt.Sprintf("| %s | %s | ~%s |\n", s.Salida, enTexto(s.EnMin), s.LlegadaEstimada))
			}
			sb.WriteString("\n")
		}
	}
	sb.WriteString("## Notas\n\n")
	for _, n := range b.Notas {
		sb.WriteString("- " + n + "\n")
	}
	return sb.String()
}

func emitBoth(b BothResult, md markdownFlag, asJSON bool, defaultName string) {
	switch {
	case asJSON && md.set:
		fail("--json y --markdown son excluyentes")
	case asJSON:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(b)
	case md.set:
		path := md.path
		if path == "" {
			path = defaultName
		}
		writeMarkdown(renderBothMarkdown(b), path)
	default:
		renderBothPretty(b)
	}
}

// ---------- comandos de listado ----------

func printStations(d Data, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(d.Estaciones)
		return
	}
	fmt.Printf("%s — %d estaciones (apiId · slug · alias · nombre · comuna · km · equipamiento)\n\n", d.Linea.Nombre, len(d.Estaciones))
	for _, s := range d.Estaciones {
		alias := "-"
		if len(s.Alias) > 0 {
			alias = strings.Join(s.Alias, ", ")
		}
		fmt.Printf("%3d  %-16s %-16s %-18s %-16s %5.1f  %s\n", s.APIID, s.Slug, alias, s.Nombre, s.Comuna, s.KmDesdePuerto, s.iconosEquipo())
	}
}

func printSearch(d Data, q string, asJSON bool) {
	sq := slugify(q)
	var hits []Station
	for _, s := range d.Estaciones {
		hay := slugify(s.Nombre + " " + s.Comuna + " " + s.Direccion)
		if strings.Contains(hay, sq) {
			hits = append(hits, s)
		}
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(hits)
		return
	}
	if len(hits) == 0 {
		fmt.Println("sin resultados para", q)
		return
	}
	for _, s := range hits {
		fmt.Printf("%3d  %-16s %-18s %s · %s · km %5.1f\n", s.APIID, s.Slug, s.Nombre, s.Comuna, s.Direccion, s.KmDesdePuerto)
	}
}

// printTramos muestra la distancia entre estaciones consecutivas y el tiempo
// estimado de cada tramo (marcha + detención), en orden de línea.
func printTramos(d Data, asJSON bool) {
	type Tramo struct {
		Desde     string  `json:"desde"`
		Hacia     string  `json:"hacia"`
		Metros    float64 `json:"metros"`
		TiempoMin float64 `json:"tiempo_min_estimado"`
	}
	ests := append([]Station(nil), d.Estaciones...)
	sort.Slice(ests, func(i, j int) bool { return ests[i].APIID < ests[j].APIID })
	var lista []Tramo
	for i := 0; i+1 < len(ests); i++ {
		m := math.Abs(ests[i+1].KmDesdePuerto-ests[i].KmDesdePuerto) * 1000
		t := m/1000/d.velMarcha()*60 + d.detEstacion()/60
		lista = append(lista, Tramo{ests[i].Nombre, ests[i+1].Nombre, math.Round(m), math.Round(t*10) / 10})
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(lista)
		return
	}
	const w = 62
	fmt.Println(paint(ansiCyan+ansiBold, "🚆 "+d.Linea.Nombre))
	fmt.Println(paint(ansiDim, "tramos entre estaciones consecutivas · calibrado a 43 km oficiales"))
	fmt.Println(line(w))
	maxM := 0.0
	for _, t := range lista {
		if t.Metros > maxM {
			maxM = t.Metros
		}
	}
	for _, t := range lista {
		bloques := int(math.Round(t.Metros / maxM * 14))
		if bloques < 1 {
			bloques = 1
		}
		bar := strings.Repeat("█", bloques)
		colorBar := ansiGreen
		if t.Metros > 3000 {
			colorBar = ansiYellow
		}
		if t.Metros > 6000 {
			colorBar = ansiMagenta + ansiBold
		}
		fmt.Printf("  %-30s %s %6.0f m %s ~%.1f min\n",
			t.Desde+" → "+t.Hacia,
			paint(colorBar, bar), t.Metros,
			paint(ansiDim, "·"),
			t.TiempoMin)
	}
	fmt.Println(line(w))
	prom := 0.0
	for _, t := range lista {
		prom += t.Metros
	}
	prom /= float64(len(lista))
	fmt.Printf("  promedio entre estaciones: %.0f m · tramo más largo: Peñablanca → Limache\n", prom)
	fmt.Println(paint(ansiYellow, "  ⚠ distancias rectas calibradas al total oficial (43 km); tiempos = marcha 54 km/h + detención ~25 s"))
}

func printTarifas(d Data, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(d.Tarifas)
		return
	}
	sort.Slice(d.Tarifas, func(i, j int) bool {
		if d.Tarifas[i].Origen != d.Tarifas[j].Origen {
			return d.Tarifas[i].Origen < d.Tarifas[j].Origen
		}
		if d.Tarifas[i].Destino != d.Tarifas[j].Destino {
			return d.Tarifas[i].Destino < d.Tarifas[j].Destino
		}
		return d.Tarifas[i].Perfil < d.Tarifas[j].Perfil
	})
	for _, t := range d.Tarifas {
		perfil := t.Perfil
		if perfil == "" {
			perfil = d.slugPerfil(t.Pasajero)
		}
		fmt.Printf("%-18s → %-18s %-14s %-14s $%d\n", t.Origen, t.Destino, etiquetaDisplay(t.Tipo), etiquetaDisplay(perfil), t.CLP)
	}
}

func printInfo(d Data, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(map[string]interface{}{
			"linea": d.Linea, "franjas": d.Franjas, "modelo_tarifario": d.ModeloTarifario,
			"perfiles": d.Perfiles, "parametros": d.Parametros, "meta": d.Meta,
		})
		return
	}
	fmt.Printf("🚆 %s\n", d.Linea.Nombre)
	fmt.Printf("   %d km · %d estaciones · serviceId %d\n", d.Linea.Km, d.Linea.Estaciones, d.Linea.ServiceID)
	fmt.Printf("   %s\n", d.Linea.Descripcion)
	fmt.Printf("\n   Fuente: %s\n   Versión horario: %s (capturado %s)\n", d.Meta.Fuente, d.Meta.Version, d.Meta.Capturado)
	fmt.Printf("   %s\n", d.Meta.Aviso)
	fmt.Println("\n   Franjas tarifarias (laboral):")
	for _, f := range d.Franjas {
		fmt.Printf("     %-15s %s–%s\n", f.Tipo, f.Desde, f.Hasta)
	}
	fmt.Println("\n   Modelo tarifario (zonas, perfil normal):")
	for letra, z := range d.ModeloTarifario.Zonas {
		n := len(z.ApiIDs)
		fmt.Printf("     Zona %s: %s (%d estaciones)\n", letra, z.Nombre, n)
	}
	for _, k := range []string{"A->A", "A->B", "A->C", "B->B", "B->C", "C->C"} {
		if c, ok := d.ModeloTarifario.Matriz[k]; ok {
			fmt.Printf("     %-5s punta $%d · fuera de punta $%d  (%s)\n", k, c.Punta, c.FueraDePunta, c.Fuente)
		}
	}
	fmt.Printf("     %s\n", d.ModeloTarifario.Nota)
	fmt.Println("\n   Perfiles de pasajero:")
	for _, p := range d.Perfiles {
		fmt.Printf("     %-14s %s\n", p.Slug, p.Nombre)
	}
	fmt.Printf("\n   Parámetros de estimación: velocidad comercial %.0f km/h\n", d.Parametros.VelocidadKmH)
	fmt.Printf("   %s\n", d.Parametros.Nota)
}
