# 🚆 merval — Tren Limache-Puerto, sin internet

CLI en Go + panel web que responden consultas del **Merval (Tren Limache-Puerto, Gran Valparaíso, Chile)** usando **solo un JSON local**: próximas salidas, llegadas estimadas, tarifas por perfil de pasajero, feriados chilenos y comparador de modos de transporte. **Cero llamadas a APIs** — todo el conocimiento está embebido.

> **Datos reales**: extraídos de la app oficial *EFE Trenes de Chile* (v1.26.7) mediante ingeniería inversa con mitmproxy + OCR del horario oficial. Registro completo en [`~/Developer/ninjascl/efe/efe.md`](../efe/efe.md).

---

## ⚡ Inicio rápido

```bash
task html        # compila y publica el panel → docs/index.html (GitHub Pages)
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

Dashboard autocontenido (un solo archivo, cero dependencias externas, funciona offline):

- **Planificador de tramo**: elige origen y destino → próximo tren con cuenta regresiva, llegada estimada, tiempo de viaje (km + paradas) y **tabla de tarifas por perfil** (capturada o fórmula), igual que el CLI
- Las **21 estaciones** con próximos trenes en ambas direcciones y **cuenta regresiva por segundo** (`en 6:42`, `¡ahora!` con pulso)
- **Selector múltiple** de estaciones (checkboxes agrupados por zona tarifaria)
- Detección automática de tipo de día, **feriados chilenos 2026-2027** (con nombre)
- Badges de frecuencia con las **ventanas de 6 min** en horario punta
- **Simulación** de fecha y hora para planificar cualquier momento
- Tabla de tarifas por zonas, fórmula documentada, ratios por perfil y las 86 tarifas capturadas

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
```

**Argumento posicional**: `merval sol` ≡ `merval --from sol`; los flags van en cualquier orden (`merval sol --json`). **Estaciones** por slug, alias (`vina`, `sol`, `aldea`, `villa`…) o nombre parcial sin acentos.

### Tres formatos de salida

| Formato | Uso |
|---|---|
| Por defecto | terminal bonita con **colores ANSI** (se desactivan solos en pipes o con `NO_COLOR`) |
| `--json` | estructura completa para LLMs/tooling (identificadores máquina) |
| `--markdown` | informe a archivo (texto legible). `--markdown=ruta.md` para ruta propia |
| `--html` | panel web autocontenido (`--html=ruta.html`) |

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
| Tramo A→B | salidas (`en N min`), llegadas, viaje y distancia, tarifas por los 5 perfiles |
| Tarifas | 86 pares capturados + matriz de zonas × ratios: estudiante 33%, adulto mayor 50%, discapacidad 50%, convenio 75% |
| Feriados | detecta automáticamente los 33 feriados nacionales de 2026-2027 (incluye traslados y el 17-sep-2027) |
| Modo GPS | a pie / vehículo / metrotren con velocidades promedio alcanzables |
| Tramos | distancia en metros entre estaciones consecutivas (`--tramos`) |

## 🧮 Modelos de estimación (transparencia)

Todo lo no capturado se estima y **se etiqueta** en el campo `fuente`:

- **Salidas**: grilla `primer servicio + n×frecuencia` con las frecuencias oficiales por día/estación (L-V 12 min base con ventanas de 6 min en Puerto y Sargento Aldea; sábado 12; domingo/festivo 15). EFE no publica minutario exacto.
- **Tiempo de viaje**: distancia geográfica calibrada a los 43 km oficiales ÷ 54 km/h de marcha **+ 25 s por estación intermedia** — calibrado con datos reales del modo Viajando (El Sol→Limache = 24 min exacto).
- **Vehículo**: 18 km/h base urbana (semáforos, cruces) + 0,8 km/h por km de recorrido, tope 50 km/h.
- Confirmado con datos: la tarifa es **por zonas, no por distancia** (Limache→Peñablanca 10,9 km = $1.030 < Limache→El Salto 28,5 km = $1.390).

## 🧮 Cálculo tarifario — fórmula inferida (validada 86/86)

Las 86 tarifas capturadas de la app revelan una estructura aditiva **exactamente determinada**:

```
tarifa = round_half_up( (base + Σ valorZona de zonas atravesadas) × ratioPerfil )

base (abordaje):   $250 punta · $150 fuera de punta    ← suplemento punta fijo: $100
valorZona:         A = $360 · B = $420 · C = $360       ← se suman TODAS las zonas origen→destino (ambas inclusive)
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

→ **base=250, A=360, B=420, C=360**. Las 86 tarifas (todas las franjas × perfiles) coinciden exactamente.

**Ejemplos:**
- El Sol→Limache punta = 250 + 420 + 360 = **$1.030** · estudiante = round(1030×0.33) = **$340** · adulto mayor = **$515**
- Puerto→Limache punta = 250 + 360 + 420 + 360 = **$1.390** · convenio = round(1390×0.75) = **$1.043** ✓ capturado
- Predicción pendiente de verificación: **B↔B (ej. Quilpué→Villa Alemana) = $670/$570**

### Recalibración: un solo número mueve todo el escalafón

```
merval.json → modeloTarifario.formula.basePunta: 250 → 300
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
task html       # compilar + generar panel → docs/index.html
task serve      # generar + servir en http://localhost:8000
task clean      # limpiar artefactos
```

## 🌐 Publicar en GitHub Pages

1. Sube este repo a GitHub
2. **Settings → Pages → Deploy from a branch** → rama `main`, carpeta `/docs`
3. Cada vez que actualices datos: `task html` + commit de `docs/index.html` + push

El panel es 100% estático (un solo HTML sin recursos externos) — funciona tal cual en Pages.

## 📦 Estructura del proyecto

```
merval/
├── main.go               # CLI completo (cero dependencias externas)
├── go.mod
├── merval.json           # TODA la data (editable sin recompilar)
├── panel.template.html   # plantilla del panel web (embebida al compilar)
├── Taskfile.yml          # build / html / serve / clean
├── docs/index.html       # panel publicado (generado por task html)
└── README.md
```

**Actualizar datos**: editar `merval.json` (tarifas nuevas de una captura, feriados 2028…) y correr `task html` — el binario prioriza el JSON externo sobre el embebido.

## 🤖 Skill para LLMs

Instalado en `~/.agents/skills/merval/SKILL.md` (OpenCode lo detecta automáticamente): un agente puede responder consultas de horarios/tarifas del Merval invocando el binario en PATH (`~/.local/bin/merval`).
