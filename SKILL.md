---
name: merval
description: Consult offline data for the Merval train (Tren Limache-Puerto, Gran Valparaíso, Chile) — estimated next departures between stations, arrival times, travel times, fares per passenger profile and multi-mode comparison (walk/car/train). Use when the user asks about Merval / Tren Limache-Puerto schedules, stations, frequencies or fares. All data comes from a local JSON (no live API calls); departures are estimates from the official frequency table, and fares come from 86 captured values plus an inferred formula.
---

# Merval — Tren Limache-Puerto (offline)

CLI: `merval` (en PATH). Repositorio: `~/Developer/ninjascl/merval/` — este
`SKILL.md` se versiona ahí; la copia instalada en `~/.agents/skills/merval/`
es un symlink a la del repo.
Funciona 100% offline: nunca llama a APIs externas.

## Comandos

| Necesidad | Comando |
|---|---|
| Próximo tren en ambas direcciones | `merval sol` (o `merval --from sol`) — hacia Puerto y hacia Limache, con cuenta regresiva |
| Tramo A→B (llegada, viaje y tarifas) | `merval --from elsol --to puerto` |
| A una hora dada | añade `--at HH:MM` |
| A una fecha dada | añade `--date YYYY-MM-DD` (detecta feriados automáticamente) |
| Destino por coordenadas | `merval --from limache --gps "-33.0400,-71.4300"` — 🚶/🚗/🚆 |
| Forzar tipo de día | `--dia laboral\|sabado\|domingo_festivo` |
| Perfil de pasajero | `--perfil normal\|estudiante\|adulto_mayor\|discapacidad\|convenio` (vacío = tabla con los 5) |
| Recalcular tarifas (what-if) | `--formula` — todo desde la base, incluso las capturadas |
| Listar estaciones | `merval --stations` |
| Buscar estación | `merval --search <texto>` |
| Tarifas capturadas | `merval --tarifas` |
| Distancias entre estaciones | `merval --tramos` |
| Info de línea, zonas y perfiles | `merval --info` |
| Salida para parsing | añade `--json` |
| Informe a archivo Markdown | `--markdown` (o `--markdown=ruta.md`) |
| Panel HTML autocontenido | `--html` (o `--html=ruta.html`) — tramo origen→destino, 21 estaciones en vivo, cuenta regresiva por segundo, selector múltiple |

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
  `"capturada"` (par exacto en las 86 capturas) o `"formula"` (fórmula
  inferida: base $250 punta/$150 fuera + valor de zonas atravesadas
  A=360/B=420/C=360, × ratio del perfil). Ratios reales: estudiante 33%,
  adulto mayor 50%, discapacidad 50%, convenio 75%.
- `frecuencia_min` + `frecuencia_detalle`: frecuencia vigente en la estación
  de origen a esa hora (ventanas de 6 min en Puerto y Sargento Aldea).
- modo `--gps` (con `--from`): `modos.a_pie` / `modos.vehiculo` /
  `modos.metrotren` (espera + tren + caminata final desde la estación más
  cercana al destino, `estacion_bajada`). **100% offline**: haversine local
  × factor de ruta y velocidades promedio parametrizadas — sin APIs de rutas.
- `desde_gps` / `hacia_gps`: coordenadas `{lat, lng}` de origen y destino.
- `fecha_consulta` + `festivo`: fecha usada y nombre del feriado si aplica.
- `primer_servicio` / `ultimo_servicio`: rango del servicio ese tipo de día.

## Caveats (decirselo al usuario)

1. Las salidas son **estimaciones** desde las frecuencias oficiales (EFE no
   publica minutario exacto): L-V 12 min base con ventanas de 6 min en Puerto
   (07:36–10:00, 16:06–19:54) y Sargento Aldea (06:48–09:30); sábado 12 min;
   domingo/festivo 15 min.
2. Llegadas y tiempos de viaje también son estimaciones (marcha 54 km/h +
   25 s por parada); la fórmula de tarifas está validada 86/86.
3. Festivos nacionales de Chile 2026 y 2027 **se detectan automáticamente**,
   incluyendo traslados (28-jun-2027, 11-oct-2027) y el feriado adicional
   17-sep-2027. Un festivo usa horario de domingo/festivo incluso si cae
   sábado (aviso en `notas`). Fuera de 2026-2027 usar `--dia domingo_festivo`.
4. Tarifas: 86 pares capturados tienen precedencia; lo no capturado se
   calcula con la fórmula inferida (etiquetado en `fuente`). Con `--formula`
   se recalcula todo desde la base (what-if: subir `formula.basePunta` en
   merval.json recalcula el escalafón completo). Predicción pendiente de
   verificar en próxima captura: B↔B = $670 punta.

## Datos y mantenimiento

Todo vive en `merval.json` (estaciones con coordenadas y km calibrados,
horarios por tipo de día, feriados 2026-2027, franjas, 86 tarifas, fórmula
y ratios). Proveniencia: capturas mitmproxy de la app *EFE Trenes de Chile*
v1.26.7 + OCR del horario oficial HORARIO-2026-1 + monitorTrip real.
Registro completo de ingeniería inversa: `~/Developer/ninjascl/efe/efe.md`.

Para actualizar datos: editar `merval.json` (el binario prioriza
`$MERVAL_DATA` o el JSON junto a él) y `task html` para regenerar el panel
publicado en `docs/index.html`.
