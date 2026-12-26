# AGENTS.md — guía para agentes de código

Instrucciones para trabajar en este repositorio con agentes (OpenCode, Claude
Code, etc.). Lo domain-specific (estaciones, tarifas, feriados, modelos de
estimación) está en `CONTRIBUTORS.md` y `SKILL.md`; aquí va lo operativo.

## Qué es

CLI en Go + panel web **PWA** que responden consultas del **Merval (Tren
Limache-Puerto, Gran Valparaíso, Chile)** con **datos 100% locales**
(`src/merval.json`): próximas salidas, llegadas estimadas, tarifas por perfil
de pasajero, feriados chilenos 2026-2027 y comparador de modos. Cero llamadas
a APIs, cero dependencias externas (solo librería estándar de Go).

## Estructura

```
src/                    # módulo Go (go.mod vive aquí)
  main.go               # CLI: modelos, resolución de estaciones, horarios, tarifas, salida
  sync.go               # --sync: actualización desde los servicios EFE en línea
  api.go                # --api: consulta directa al RPC público ms4 (tiempo real, caché 30 s)
  merval.php            # puente CORS al RPC ms4 (deploy propio: ninjas.cl/merval/merval.php; mapea apiId 20,21 → ms4 19,20 y parcela llamadas)
  pwa.go                # assets PWA: íconos PNG (dibujados con stdlib), manifest.json, sw.js
  merval.json           # TODA la data (incrustada al compilar, editable sin recompilar)
  panel.template.html   # plantilla del panel web (incrustada; placeholder __DATA__)
  efe-auth.json         # credenciales EFE para --sync (GITIGNORED, nunca commitear)
  fotos/                # fotos de estaciones (go:embed) + fotos.json con atribución
docs/                   # panel PWA publicado (GitHub Pages) — GENERADO, no editar a mano
dist/                   # ejecutables de release multiplataforma (task dist) — generado, gitignored
Taskfile.yml            # build / dist / html / serve / clean
SKILL.md                # skill para LLMs (consultas de horarios/tarifas vía el CLI)
```

## Reglas del repo

- **Go stdlib only**: no agregar dependencias a `src/go.mod`. Los íconos PNG
  se dibujan con `image/png` en `pwa.go`. Único contenido binario versionado:
  `src/fotos/` (fotos de estaciones con atribución en `fotos.json`, embebidas
  con `go:embed`, publicadas en `docs/fotos/` y precacheadas por el SW).
  Cambiar una foto = reemplazar el jpg + actualizar `fotos.json` + `task html`.
- **`go:embed` amarra la data al código**: `merval.json` y
  `panel.template.html` DEBEN vivir en `src/` junto a los `.go` (embed no ve
  directorios padres). No moverlos sin tocar los embeds de `main.go`.
- **Idioma**: comentarios, mensajes de CLI/UI y documentación en español.
- **`docs/` es generado**: se regenera entero con `task html`. El hash del
  HTML final versiona el caché del service worker (`pwa.go`); cambiar datos o
  plantilla y regenerar basta para que la PWA se auto-actualice.
- **Offline-first**: el panel renderiza primero con toda la data incrustada en el
  HTML (el SW la precachea). Al cargar, cada 2 min (`SYNC_AUTO_MS`, solo con la
  pestaña visible — refresco inmediato al volver a ella vía `visibilitychange`)
  y al cambiar la selección, sincroniza en background las estaciones visibles
  contra el puente propio (`src/merval.php`, deploy en
  ninjas.cl/merval/): escalonado (400 ms entre estaciones, orden de línea),
  solo el puente `merval.php` (sin proxies públicos), aborta tras 2
  fallos, respeta el TTL dinámico de localStorage (`merval.sync.v1`, 45/120 s) y salta las
  estaciones descartadas por el usuario (`sincDescartadas`); las tarjetas
  pasan de estimación a datos EFE a medida que llegan. El planificador de tramo
  usa las salidas reales del origen con llegada estimada del modelo local
  (trenes que no alcanzan el destino, atenuados); su origen se incluye en la
  pasada aunque su tarjeta no esté visible y se sincroniza al cambiarlo.
  El botón 🔄 sincroniza
  una estación a pedido contra el mismo puente `merval.php`.
  Links externos: Google Maps.
- **Hora siempre `America/Santiago`** en el panel, independiente de la zona
  del navegador que lo ve. La zona usada se muestra bajo el reloj.
- **gofmt**: archivos históricos pueden traer formato viejo; formatear solo
  archivos nuevos o muy editados para no llenar el diff de ruido.
- **Secretos**: `src/efe-auth.json` (gitignored) o env `MERVAL_EFE_*`. Nunca
  commitear credenciales ni output de `--sync` que las contenga.

## Comandos

```bash
task build                  # compila src/ → ./merval (datos y plantilla incrustados)
task dist                   # ejecutables de release → dist/: windows-x64, linux-x64, macos-x64, macos-arm64
task html                   # build + panel PWA → docs/ (GitHub Pages)
task serve                  # sirve docs/ en http://localhost:8000
task clean                  # borra binario, dist/, docs/ y assets sueltos en la raíz
go vet -C src ./...         # vet (el módulo vive en src/, no en la raíz)
go test -C src ./...        # regression: el --sync preserva estaciones (GPS/km calibrados)
go build -C src -o ../merval .   # build manual equivalente a task build
./merval sol                # smoke test del CLI (próximo tren desde El Sol)
./merval --sync --sync-dry  # plan de sync SIN red ni escritura (seguro)
```

`task dist` compila con `CGO_ENABLED=0`, `-trimpath` y `-ldflags "-s -w"`
(binarios estáticos, sin símbolos de debug, sin rutas locales); los datos
quedan incrustados igual que en el build normal, así que cada ejecutable de
`dist/` funciona standalone en su plataforma.

## Versionado (SEMVER) — `VERSION`

- `VERSION` (raíz) guarda la versión actual en `MAJOR.MINOR.PATCH` (ej. `1.1.0`).
  **No editar a mano**: la manejan los workflows.
- **Cada push a `main` sube el patch automáticamente** —
  `.github/workflows/version-patch.yml` (commit bot `chore(version): bump patch`,
  solo toca `VERSION`, por eso el workflow usa `paths-ignore` y no se engancha).
- **Release manual**: Actions → workflow **release** → Run workflow. Sube el
  **minor**, **resetea el patch a 0**, compila `dist/` (windows-x64, linux-x64,
  macos-x64, macos-arm64), genera el changelog con los commits desde el último
  tag (excluye los `chore(version)`) y crea el release de GitHub con los
  ejecutables adjuntos y tag `vX.Y.Z`.

## Flujo de datos

1. `src/merval.json` es la fuente de verdad. El binario lo incrusta y en
   runtime prioriza: `$MERVAL_DATA` > `./merval.json` > `./src/merval.json` >
   JSON junto al ejecutable (y su `src/`) > incrustado. `--sync` escribe
   quirúrgicamente sobre el archivo que cargó.
2. `--html` inyecta el JSON en `panel.template.html` (`__DATA__`) y genera los
   assets PWA en el mismo directorio del HTML.
3. **Lógica duplicada a propósito**: el cálculo de salidas/tarifas/viajes
   existe en Go (CLI) y en JS (plantilla). Un cambio de modelo tarifario o de
   frecuencias debe reflejarse en AMBOS y en la documentación de la fórmula.
4. Si se editan datos o plantilla: regenerar `docs/` con `task html` antes de
   commitear (Pages publica `docs/` tal cual).

## `--sync` (usar con cuidado)

Consulta los servicios EFE en línea con el UA de la app oficial
(`okhttp/4.9.2`): franjas, próximos trenes reales (RPC `ms4`) y tarifas por
zona × perfil × franja, validando contra la fórmula inferida. Cortesía:
pausa de 400 ms (`--sync-delay`, mínimo 200), reintentos ×3 con backoff,
dedup por zonas. `--sync-full` (barrido de 420 tramos) solo bajo pedido
explícito. `--sync-dry` es seguro: planifica sin red ni escritura.

## Verificación antes de terminar

- `go vet -C src ./...` limpio; `go test -C src ./...` en verde; `task build && task html` sin errores.
- `./merval sol` y `./merval --from elsol --to puerto --at 07:15` responden.
- Si se tocó `panel.template.html`: extraer el `<script>` del `docs/index.html`
  generado y validarlo (`node --check`); revisar el panel con `task serve`.
- Si se tocó `pwa.go`: validar `manifest.json` (JSON) y `sw.js` (`node --check`).
- No commitear sin regenerar `docs/` si cambiaron datos o plantilla.

## Referencia rápida del CLI

```bash
merval <estación>                          # ambas direcciones (≡ --from)
merval --from elsol --to puerto [--at 07:15] [--date 2026-12-25] [--perfil estudiante]
merval --from limache --gps "-33.04,-71.43" # comparador 🚶/🚗/🚆
merval --stations | --search quilpue | --tarifas | --tramos | --info
merval --json | --markdown[=ruta.md]       # salida para tooling / informe
merval --html[=ruta.html]                  # panel PWA + assets
```

Estaciones por slug, alias (`vina`, `sol`, `aldea`, `villa`…) o nombre parcial
sin acentos. Detalle completo de modelos y derivación tarifaria: `CONTRIBUTORS.md`.
