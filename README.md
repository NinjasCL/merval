# 🚆 Merval — Tren Limache-Puerto

CLI en Go + panel web que responden consultas del **Merval (Tren Limache-Puerto, Gran Valparaíso, Chile)** usando **solo un JSON local**: próximas salidas, llegadas estimadas, tarifas por perfil de pasajero, feriados chilenos y comparador de modos de transporte. **Cero llamadas a APIs**. El panel es una **PWA instalable que funciona sin conexión**: horarios, tarifas y estaciones quedan guardados en el equipo.

---

## ⚡ Inicio rápido

```bash
task html        # compila y publica el panel PWA → docs/ (GitHub Pages)
task serve       # preview local en http://localhost:8000
```

O directamente el CLI:

```bash
merval sol                       # próximo tren hacia Puerto y hacia Limache
merval --from elsol --to puerto  # tramo: salidas, llegadas, tarifas por perfil
merval --html                    # panel HTML autocontenido
```

---

## 🖥️ El panel web (`merval --html`)

Dashboard autocontenido (un solo archivo, cero dependencias externas) publicado como **PWA instalable y usable offline**:

- **Planificador de tramo**: elige origen y destino → próximo tren con cuenta regresiva, llegada estimada, tiempo de viaje (km + paradas) y **tabla de tarifas por perfil** (capturada o fórmula), igual que el CLI. Con el auto-sync activo, las salidas del origen son las **reales de EFE** (🟢) con llegada estimada del modelo local; los trenes que no alcanzan el destino (terminal intermedia) se muestran atenuados con su terminal real
- Las **21 estaciones** con próximos trenes en ambas direcciones y **cuenta regresiva por segundo** (`en 6:42`, `¡ahora!` con pulso)
- **Selector múltiple** de estaciones (checkboxes agrupados por zona tarifaria)
- Detección automática de tipo de día, **feriados chilenos 2026-2027** (con nombre)
- **Hora siempre en America/Santiago** (GMT-3 en verano / GMT-4 en invierno), independiente de la zona horaria del navegador que lo ve — la zona usada se muestra bajo el reloj y la simulación se interpreta como hora de Santiago
- **Ficha completa al hacer clic en el nombre** de cada estación: modal con **foto de la estación (21/21)** — 19 de Wikimedia Commons con atribución CC visible bajo la foto, El Sol y Hospital desde Google Maps —, **estaciones vecinas clicables** (⬇️ hacia Puerto / ⬆️ hacia Limache — se puede recorrer toda la línea desde el modal), GPS, **link a Google Maps** (ver ubicación y cómo llegar), dirección, calles colindantes, equipamiento, combinaciones y entornos — **cada POI también enlaza a Google Maps** (por coordenadas EFE, o búsqueda por nombre si no las tiene); íconos rápidos con tooltip en cada tarjeta (🚲 ♿ 📶 🛣️ 🗺️). Las fotos van incrustadas en el binario, publicadas en `docs/fotos/` y precacheadas por el service worker (disponibles offline)
- Badges de frecuencia con las **ventanas de 6 min** en horario punta
- **Simulación** de fecha y hora para planificar cualquier momento (los campos parten precargados con la hora actual de Santiago; «Hora Actual» los restaura)
- **🔄 Sincronización por estación**: botón en cada tarjeta que consulta los próximos trenes reales al servidor de EFE (ms4 — la misma API pública que usa la app oficial, sin cuenta) y los muestra con cuenta regresiva, hora de sincronización y el destino de cada servicio («→ Puerto»). Además, **al cargar la página, cada 2 minutos —solo con la pestaña visible: al volver a ella se refresca de inmediato— y al cambiar la selección**, las estaciones visibles se sincronizan solas de forma escalonada —solo contra el puente propio, respetando el caché— mostrando primero el cálculo local y pasando cada tarjeta a datos EFE a medida que llegan. El dato se guarda en `localStorage`: no se repite la consulta dentro del minuto y queda disponible sin conexión (💾). «↩ volver a la estimación» regresa al cálculo local. Nota técnica: EFE no expone CORS, por lo que la consulta pasa por un **puente propio** —`merval.php` (`src/`) desplegado en `https://ninjas.cl/merval/merval.php`, con caché dinámica (45 s si hay «cercano», 120 s si no), parcelado de llamadas (≥250 ms entre consultas a EFE + tope global por minuto), límite por IP y **acceso restringido** a llamadas desde `ninjascl.github.io` o `ninjas.cl` (el resto recibe `403 NO AUTORIZADO`)—, sin proxies públicos de respaldo. El RPC de EFE solo conoce orígenes `1-20` (20=Limache), mientras `merval.json` tiene 21 estaciones: el puente (y el panel/CLI) mapea `apiId >= 20` a `apiId - 1` para que Limache sincronice en vez de devolver `COD-100`. La API no está documentada para terceros — los tiempos no están confirmados como tiempo real estricto.
- Tabla de tarifas por zonas, fórmula documentada, ratios por perfil y todas las tarifas capturadas (mitmproxy + validaciones en viaje real + `merval --sync`)

## 📱 PWA: instalar y usar sin conexión

El panel es una **PWA**: se instala en teléfono o escritorio y funciona **sin internet**.

- **Cómo funciona**: `merval --html` escribe junto al HTML un `manifest.json` (identidad de la app), un `sw.js` (service worker) e íconos PNG (192/512 + maskable + apple-touch). Como toda la data va **incrustada dentro del HTML**, precachear el documento basta para dejar horarios, tarifas y estaciones guardados localmente. La versión del caché es el **hash del HTML generado**: al publicar datos nuevos (`task html`), el SW se actualiza solo, limpia los cachés anteriores y la pestaña abierta se recarga para mostrar los datos frescos.
- **Estrategia del service worker**: navegación → red primero (datos frescos cuando hay conexión) con caché de respaldo sin red; assets → caché primero con revalidación en segundo plano.
- **Instalar**: Chrome/Edge/Android → botón "📲 Instalar app" del panel o ícono de instalación de la barra de direcciones. iPhone/iPad → Compartir → "Agregar a pantalla de inicio".
- **Preferencias locales**: las estaciones visibles y el origen/destino del planificador se guardan en el navegador (`localStorage`) y se restauran al abrir.
- **Indicador de estado**: bajo el reloj, "✓ lista para usar sin conexión" cuando el SW ya controla la página, o "📴 sin conexión · usando los datos guardados" cuando no hay red.
- **Sin service worker** (abrir el archivo directo con `file://`): el HTML sigue siendo autocontenido y funciona igual; solo no hay instalación ni caché.
- **SEO y redes**: Open Graph y Twitter Cards (`summary_large_image`) con imagen 1200×630 —foto de la Estación El Sol de Wikimedia Commons, crédito en el footer—, `canonical`, `robots.txt`, `sitemap.xml` y datos estructurados JSON-LD (WebSite + WebApplication con `aggregateRating`, configurable en `src/merval.json → meta.valoracion`). La URL canónica vive en `src/merval.json → meta.sitio`.

## 📋 El CLI

```bash
merval sol                                   # ambas direcciones (≡ merval --from sol)
merval --from elsol --to puerto              # tramo específico
merval --from limache --to puerto --at 07:15 # a una hora dada
merval --from sol --to vina --date 2026-12-25 --at 10:00      # fecha futura (feriados)
merval --from limache --gps "-33.0400,-71.4300"              # 🚶/🚗/🚆 comparador
merval --from sol --to vina --perfil estudiante              # un perfil de tarifa
merval --stations | --search quilpue | --tarifas | --tramos | --info
merval --from sol --to vina --json           # para LLMs/tooling
merval --from sol --to vina --markdown       # informe Markdown a archivo
merval --html                                # panel HTML autocontenido
merval --sync                                # actualizar src/merval.json desde los servicios EFE
merval --api sol                             # 🟢 próximos trenes REALES desde el servidor EFE (caché 30 s)
merval --api --from elsol --to limache       # tramo en tiempo real: filtra trenes que no llegan + llegada estimada
```

**`--sync`** — refresca `src/merval.json` consultando los mismos servicios en línea que la app EFE (UA `okhttp/4.9.2`): franjas oficiales, próximos trenes reales por estación (RPC `ms4`, sección `tiempoReal` del JSON) y tarifas por zona × perfil × franja (`calculateTariff`), validando cada valor contra la fórmula. Cortesía: pausa de 400 ms entre consultas (`--sync-delay`), reintentos con backoff y deduplicación por zonas (`--sync-full` para el barrido literal de los 420 tramos; `--sync-dry` para solo planificar). Credenciales en `src/efe-auth.json` (junto al JSON; gitignored) o env `MERVAL_EFE_*`.

**`--api`** — consulta **directamente** el RPC público de tiempo real de Metro Valparaíso (`ms4.metrovalparaiso.cl`, el mismo que usa la app EFE, **sin cuenta**) por estación (`--api sol` → ambas direcciones) o por tramo (`--api --from elsol --to limache`: filtra los trenes que no alcanzan el destino por su terminal «Hasta …» y estima la llegada con el modelo local de viaje). Con **caché local de 30 s** igual al puente web (`merval.php`): consultas repetidas no salen a la red y los «N minutos» se anclan al instante original de la consulta, sin deriva. Soporta `--json` y `--markdown`.

**Argumento posicional**: `merval sol` ≡ `merval --from sol`; los flags van en cualquier orden (`merval sol --json`). **Estaciones** por slug, alias (`vina`, `sol`, `aldea`, `villa`…) o nombre parcial sin acentos.

### Tres formatos de salida

| Formato | Uso |
|---|---|
| Por defecto | terminal bonita con **colores ANSI** (se desactivan solos en pipes o con `NO_COLOR`) |
| `--json` | estructura completa para LLMs/tooling (identificadores máquina) |
| `--markdown` | informe a archivo (texto legible). `--markdown=ruta.md` para ruta propia |
| `--html` | panel web PWA autocontenido: HTML + manifest + service worker e íconos (`--html=ruta.html`) |

### Estaciones — slugs y alias

| Estación | Slug | Alias |
|---|---|---|
| Viña del Mar | `vinadelmar` | `vina` |
| El Salto | `elsalto` | `salto` |
| El Sol | `elsol` | `sol` |
| El Belloto | `elbelloto` | `belloto` |
| Las Américas | `lasamericas` | `americas` |
| La Concepción | `laconcepcion` | `concepcion` |
| Villa Alemana | `villaalemana` | `villa` |
| Sargento Aldea | `sargentoaldea` | `aldea`, `sargento` |

Las de una palabra se usan directo: `puerto`, `bellavista`, `francia`, `baron`, `portales`, `recreo`, `miramar`, `hospital`, `chorrillos`, `valencia`, `quilpue`, `penablanca`, `limache`. Los acentos se ignoran (`viña` ≡ `vina`).

---

## 🎯 Qué sabe responder

| Consulta | Respuesta |
|---|---|
| Próximo tren en una estación | ambas direcciones con cuenta regresiva y llegada estimada al terminal |
| Ficha de estación | dirección, **calles colindantes** (OpenStreetMap, ≤120 m), equipamiento (🚲 EFE Bike, ♿, 📶, 🏧…), entornos/POI y combinaciones de transporte |
| Tramo A→B | salidas (`en N min`), llegadas, viaje y distancia, tarifas por los 5 perfiles |
| Tarifas | pares capturados (mitmproxy + viaje real + `--sync`) + matriz de zonas × ratios: estudiante 33%, adulto mayor 50%, discapacidad 50%, convenio 75% |
| Feriados | detecta automáticamente los 33 feriados nacionales de 2026-2027 (incluye traslados y el 17-sep-2027) |
| Modo GPS | a pie / vehículo / metrotren con velocidades promedio alcanzables |
| Tramos | distancia en metros entre estaciones consecutivas (`--tramos`) |

## 🧮 Modelos de estimación (transparencia)

Todo lo no capturado se estima y **se etiqueta** en el campo `fuente`:

- **Salidas**: grilla `primer servicio + n×frecuencia` con las frecuencias oficiales por día/estación (L-V 12 min base con ventanas de 6 min en Puerto y Sargento Aldea; sábado 12; domingo/festivo 15). EFE no publica minutario exacto.
- **Tiempo de viaje**: distancia geográfica calibrada a los 43 km oficiales ÷ 54 km/h de marcha **+ 25 s por estación intermedia** — calibrado con datos reales del modo Viajando (El Sol→Limache = 24 min exacto).
- **Vehículo**: 18 km/h base urbana (semáforos, cruces) + 0,8 km/h por km de recorrido, tope 50 km/h.
- Confirmado con datos: la tarifa es **por zonas, no por distancia** (Limache→Peñablanca 10,9 km = $1.030 < Limache→El Salto 28,5 km = $1.390).

## 🧮 Cálculo tarifario 

```
tarifa = round_half_up( (base + Σ valorZona de zonas atravesadas) × ratioPerfil )
         tramos dentro de una MISMA zona → base + valorMismaZona ($360)

base (abordaje):   $250 punta · $150 fuera de punta    ← suplemento punta fijo: $100
valorZona:         A = $360 · B = $420 · C = $360       ← se suman TODAS las zonas origen→destino (ambas inclusive)
valorMismaZona:    $360                                  ← A↔A, B↔B y C↔C cobran lo mismo (capturado por --sync)
ratioPerfil:       normal 100% · estudiante 33% · adulto mayor 50% · discapacidad 50% · convenio 75%
redondeo:          half-up (verificado: 610 × 0.75 = 457.5 → 458)
```

**Derivación** — el sistema de ecuaciones tiene solución única:

| Ecuación (punta) | Dato capturado |
|---|---|
| `base + A = 610` | Puerto→Barón/Viña (A↔A) |
| `base + A + B = 1030` | Puerto→Quilpué/V. Alemana (A↔B) |
| `base + A + B + C = 1390` | Puerto→Limache (A↔C) |
| `base + B + C = 1030` | Limache→Quilpué…Peñablanca (B↔C) |
| `base + C = 610` | Limache→Limache (C↔C) |

→ **base=250, A=360, B=420, C=360**. Todas las tarifas capturadas (mitmproxy + validación en viaje real + `--sync`) coinciden exactamente.

**Ejemplos:**
- El Sol→Limache punta = 250 + 420 + 360 = **$1.030** · estudiante = round(1030×0.33) = **$340** · adulto mayor = **$515**
- Puerto→Limache punta = 250 + 360 + 420 + 360 = **$1.390** · convenio = round(1390×0.75) = **$1.043** ✓ capturado
- Quilpué→Villa Alemana (misma zona B) = 250 + 360 = **$610** punta / $510 fuera ✓ capturado por `--sync` (2026-12-24). La predicción teórica B↔B = $670/$570 resultó **falsa**: EFE cobra la misma zona a valor fijo, no al valor nominal de la zona

### Recalibración: un solo número mueve todo el escalafón

```
merval.json (src/) → modeloTarifario.formula.basePunta: 250 → 300
```

```bash
merval --from puerto --to limache --at 08:00 --formula
   normal        $1440      fórmula inferida     ← antes $1390
   estudiante    $475       fórmula inferida     ← antes $459
   convenio      $1080      fórmula inferida     ← antes $1043
```

- **Sin `--formula`**: las tarifas **capturadas** tienen precedencia (dato real) y la fórmula estima lo no capturado
- **Con `--formula`** (what-if): recalcula **todo** desde la base — útil para simular el alza tarifaria anual
- Cada valor declara su origen en `fuente`: `capturada` / `fórmula inferida`

---

## 🛠️ Tareas (Taskfile)

```bash
task --list     # ver todas
task build      # compilar el binario
task dist       # ejecutables de release → dist/: windows-x64, linux-x64, macos-x64 y macos-arm64
task html       # compilar + generar panel PWA → docs/
task serve      # generar + servir en http://localhost:8000
task clean      # limpiar artefactos
```

## 📦 Estructura del proyecto

```
merval/
├── src/                    # módulo Go — go:embed exige que la data viva junto al código
│   ├── main.go             # CLI completo (cero dependencias externas)
│   ├── sync.go             # --sync: actualización desde los servicios EFE
│   ├── api.go              # --api: consulta al RPC público ms4 (tiempo real, caché 30 s)
│   ├── pwa.go              # assets PWA: manifest, service worker e íconos PNG (stdlib)
│   ├── merval.json         # TODA la data (editable sin recompilar)
│   ├── panel.template.html # plantilla del panel web (incrustada al compilar)
│   ├── merval.php          # puente CORS al RPC ms4 (deploy: ninjas.cl/merval/merval.php)
│   ├── fotos/             # fotos de estaciones (incrustadas; atribución en fotos.json)
│   ├── efe-auth.json       # credenciales EFE para --sync (gitignored)
│   └── go.mod
├── docs/                   # panel PWA publicado: index.html + manifest + sw.js + íconos
├── dist/                   # ejecutables multiplataforma (task dist; gitignored)
├── Taskfile.yml            # build / dist / html / serve / clean
├── SKILL.md                # skill para LLMs (OpenCode lo detecta solo)
├── AGENTS.md               # guía para agentes de código
└── README.md
```

**Actualizar datos**: `merval --sync` (desde los servicios EFE en línea: tarifas, franjas y próximos trenes reales) o editar `src/merval.json` a mano (feriados 2028…), y correr `task html` — el binario prioriza `$MERVAL_DATA` > `./merval.json` > `./src/merval.json` > un JSON junto al ejecutable > el incrustado.

## 🤖 Skill para LLMs

Versionado en el repo como **`SKILL.md`** . OpenCode lo detecta automáticamente: un agente puede responder consultas de horarios/tarifas del Merval invocando el binario en PATH (`~/.local/bin/merval`).

## 📄 Licencia

[MIT](LICENSE) © [Ninjas.cl](https://ninjas.cl)
