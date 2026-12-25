---
name: merval
description: Consult offline data for the Merval train (Tren Limache-Puerto, Gran Valparaíso, Chile) — estimated next departures between stations, arrival times, travel times, fares per passenger profile and multi-mode comparison (walk/car/train). Use when the user asks about Merval / Tren Limache-Puerto schedules, stations, frequencies or fares. All data comes from a local JSON (no live API calls, except the explicit `merval --sync` refresh); departures are estimates from the official frequency table, and fares come from all captured values (mitmproxy + field validations + sync refreshes) plus an inferred formula validated against every capture.
---

# Merval — Tren Limache-Puerto (offline)

CLI: `merval` (en PATH). Repositorio: `~/Developer/ninjascl/merval/` — este
`SKILL.md` se versiona ahí; la copia instalada en `~/.agents/skills/merval/`
es un symlink a la del repo.
Funciona offline: nunca llama a APIs externas, SALVO con `merval --sync`
(actualización explícita desde los servicios oficiales de EFE).

## Comandos

| Necesidad | Comando |
|---|---|
| Próximo tren en ambas direcciones | `merval sol` (o `merval --from sol`) — hacia Puerto y hacia Limache, con cuenta regresiva; incluye la **ficha de la estación**: dirección, calles colindantes, equipamiento, entornos y combinaciones |
| Tramo A→B (llegada, viaje y tarifas) | `merval --from elsol --to puerto` |
| A una hora dada | añade `--at HH:MM` |
| A una fecha dada | añade `--date YYYY-MM-DD` (detecta feriados automáticamente) |
| Destino por coordenadas | `merval --from limache --gps "-33.0400,-71.4300"` — 🚶/🚗/🚆 |
| Forzar tipo de día | `--dia laboral\|sabado\|domingo_festivo` |
| Perfil de pasajero | `--perfil normal\|estudiante\|adulto_mayor\|discapacidad\|convenio` (vacío = tabla con los 5) |
| Recalcular tarifas (what-if) | `--formula` — todo desde la base, incluso las capturadas |
| Refrescar datos desde EFE | `merval --sync` — franjas, próximos trenes reales por estación (sección `tiempoReal`) y tarifas; cortés con los servidores (pausa 400 ms, `--sync-delay`, `--sync-dry`, `--sync-full`) |
| Listar estaciones | `merval --stations` |
| Buscar estación | `merval --search <texto>` |
| Tarifas capturadas | `merval --tarifas` |
| Distancias entre estaciones | `merval --tramos` |
| Info de línea, zonas y perfiles | `merval --info` |
| Salida para parsing | añade `--json` |
| Informe a archivo Markdown | `--markdown` (o `--markdown=ruta.md`) |
| **Próximos trenes reales** (servidor EFE, sin cuenta) | `merval --api sol` (ambas direcciones) o `--api --from elsol --to limache` (tramo: filtra trenes que no llegan y estima llegada); **caché local de 30 s** |
| Panel HTML autocontenido | `--html` (o `--html=ruta.html`) — tramo origen→destino, 21 estaciones en vivo, cuenta regresiva por segundo, selector múltiple; **hora siempre America/Santiago** (mostrada bajo el reloj) independiente de la zona del navegador; **clic en el nombre de una estación abre su ficha completa** (GPS + link a Google Maps, dirección, calles, equipamiento, entornos, combinaciones); genera además los assets **PWA** (manifest, service worker e íconos) para instalarlo y usarlo **offline** |

El argumento posicional equivale a `--from`; los flags van en cualquier orden
(`merval sol --json`, `merval --at 09:00 sol`).

## Slugs y alias de estaciones

Slugs: `puerto, bellavista, francia, baron, portales, recreo, miramar, vinadelmar,
hospital, chorrillos, elsalto, valencia, quilpue, elsol, elbelloto,
lasamericas, laconcepcion, villaalemana, sargentoaldea, penablanca, limache`

Alias (estaciones multi-palabra): `vina` (Viña del Mar), `salto` (El Salto),
`sol` (El Sol), `belloto` (El Belloto), `americas` (Las Américas),
`concepcion` (La Concepción), `villa` (Villa Alemana), `aldea`/`sargento`
(Sargento Aldea).

Nombres parciales sin acentos se auto-resuelven si no son ambiguos; ante
ambigüedad el comando sugiere candidatos. Los acentos se ignoran
(`viña` ≡ `vina`).

## Interpretación de la salida

- `salidas[]`: hasta 3 salidas futuras, cada una con `salida`, `en_min`
  (minutos hasta la salida), `llegada_estimada` y `viaje_min` (primera sola si
  el servicio aún no inicia; vacío con nota si ya terminó).
- sin `--to` (ambas direcciones): el JSON trae `hacia_puerto` y
  `hacia_limache`, cada uno con la estructura completa.
- `viaje_min_estimado` / `distancia_km`: distancia geográfica calibrada a los
  43 km oficiales ÷ 54 km/h de marcha **+ 25 s por estación intermedia** —
  calibrado con datos reales del modo Viajando (El Sol→Limache = 24 min exacto;
  línea completa ≈ 56 min).
- `tarifas[]`: una fila por perfil (los 5 por defecto). `fuente`:
  `"capturada"` (par exacto en las capturas) o `"formula"` (fórmula
  inferida: base $250 punta/$150 fuera + valor de zonas atravesadas
  A=360/B=420/C=360 — misma zona → base + $360 — × ratio del perfil).
  Ratios reales: estudiante 33%, adulto mayor 50%, discapacidad 50%,
  convenio 75%.
- `frecuencia_min` + `frecuencia_detalle`: frecuencia vigente en la estación
  de origen a esa hora (ventanas de 6 min en Puerto y Sargento Aldea).
- modo `--gps` (con `--from`): `modos.a_pie` / `modos.vehiculo` /
  `modos.metrotren` (espera + tren + caminata final desde la estación más
  cercana al destino, `estacion_bajada`). **100% offline**: haversine local
  × factor de ruta y velocidades promedio parametrizadas — sin APIs de rutas.
- `desde_gps` / `hacia_gps`: coordenadas `{lat, lng}` de origen y destino.
- sin `--to`, el JSON además trae la **ficha de la estación**: `direccion`,
  `equipamiento[]` (🚲 EFE Bike, ♿ Discapacidad, 📶 Wifi, 🏧 Cajero…, desde
  `getStationData` de la app EFE), `entornos[]` (POIs oficiales con nombre y
  coordenadas), `calles[]` (colindantes, ≤120 m, desde OpenStreetmap/Overpass,
  ordenadas por cercanía) y `combinaciones[]` (solo Puerto tiene: trolebuses,
  colectivos, buses). No existe "historia de la estación" en los servicios EFE.
- `fecha_consulta` + `festivo`: fecha usada y nombre del feriado si aplica.
- `primer_servicio` / `ultimo_servicio`: rango del servicio ese tipo de día.

## Caveats (decirselo al usuario)

1. Las salidas son **estimaciones** desde las frecuencias oficiales (EFE no
   publica minutario exacto): L-V 12 min base con ventanas de 6 min en Puerto
   (07:36–10:00, 16:06–19:54) y Sargento Aldea (06:48–09:30); sábado 12 min;
   domingo/festivo 15 min.
2. Llegadas y tiempos de viaje también son estimaciones (marcha 54 km/h +
   25 s por parada); la fórmula de tarifas está validada contra todas las
   capturas (mitmproxy + viaje real + `--sync`). Resuelto por `--sync`
   (2026-12-24): B↔B = $610/$510 — la predicción $670/$570 era falsa; los
   tramos de misma zona cobran base + $360, no el valor nominal de la zona.
3. Festivos nacionales de Chile 2026 y 2027 **se detectan automáticamente**,
   incluyendo traslados (28-jun-2027, 11-oct-2027) y el feriado adicional
   17-sep-2027. Un festivo usa horario de domingo/festivo incluso si cae
   sábado (aviso en `notas`). Fuera de 2026-2027 usar `--dia domingo_festivo`.
4. Tarifas: los pares capturados tienen precedencia; lo no capturado se
   calcula con la fórmula inferida (etiquetado en `fuente`). Con `--formula`
   se recalcula todo desde la base (what-if: subir `formula.basePunta` en
   src/merval.json recalcula el escalafón completo).
5. `tiempoReal` en src/merval.json es la **instantánea** del último `merval
   --sync` (fecha incluida): próximos trenes reales por estación/dirección
   desde el RPC ms4 de Metro Valparaíso. No es "en vivo" — refresca solo al
   correr `--sync` de nuevo.

## Datos y mantenimiento

Todo vive en `src/merval.json` (junto al código Go: go:embed lo incrusta en
el binario; estaciones con coordenadas y km calibrados,
ficha por estación —equipamiento, entornos y combinaciones desde
`getStationData` de la app, calles colindantes desde OpenStreetMap—,
horarios por tipo de día, feriados 2026-2027, franjas, tarifas capturadas,
fórmula con regla de misma zona, ratios e instantánea `tiempoReal`).
Proveniencia: capturas mitmproxy de la app *EFE Trenes de Chile* v1.26.7 +
OCR del horario oficial HORARIO-2026-1 + monitorTrip real + `merval --sync`
(servicios EFE en línea, mismos endpoints y UA que la app; credenciales en
`src/efe-auth.json` junto al JSON — gitignored — o env `MERVAL_EFE_*`).
Registro completo de ingeniería inversa: `~/Developer/ninjascl/efe/efe.md`.

Para actualizar datos: `merval --sync` (consulta los servicios EFE en línea
— franjas, próximos trenes reales por estación y tarifas por zona × perfil ×
franja, con pausas corteses de 400 ms; `--sync-dry` para planificar sin
consultar) o editar `src/merval.json` a mano (el binario prioriza `$MERVAL_DATA`
> `./merval.json` > `./src/merval.json` > JSON junto al binario > incrustado), y
`task html` para regenerar el panel PWA publicado en
`docs/` (index.html + manifest + sw.js + íconos).
