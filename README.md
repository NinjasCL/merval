# 🚆 Merval — Tren Limache-Puerto

CLI en Go + panel web PWA que responden consultas del **Merval (Tren
Limache-Puerto, Gran Valparaíso, Chile)** con **datos 100% locales**: próximas
salidas, llegadas estimadas, tarifas por perfil de pasajero, feriados chilenos
2026-2027 y comparador de modos de transporte. Cero llamadas a APIs; el panel
es una **PWA instalable que funciona sin conexión**.

## ⚡ Inicio rápido

```bash
task html        # compila y publica el panel PWA → docs/ (GitHub Pages)
task serve       # preview local en http://localhost:8000
```

O directamente el CLI:

```bash
merval sol                       # próximo tren hacia Puerto y hacia Limache
merval --from elsol --to puerto  # tramo: salidas, llegadas, tarifas por perfil
```

## 📚 Documentación

- [`CONTRIBUTORS.md`](CONTRIBUTORS.md) — **créditos, procedencia de los datos,
  metodología de estimación, cálculo tarifario** y documentación completa del
  panel, la PWA y el CLI
- [`SKILL.md`](SKILL.md) — skill para LLMs (consultas de horarios/tarifas vía
  el CLI)
- [`AGENTS.md`](AGENTS.md) — guía operativa para agentes de código

## 📄 Licencia

[MIT](LICENSE) © [Ninjas.cl](https://ninjas.cl)
