// pwa.go — assets PWA del panel: manifest, service worker e íconos.
//
// "merval --html" escribe junto al panel todo lo que el navegador necesita
// para instalarlo y usarlo sin conexión:
//
//	manifest.json        identidad de la app (nombre, colores, íconos, scope)
//	sw.js                service worker: precacha el panel — los datos viajan
//	                     DENTRO del HTML, así que cachearlo es guardar los
//	                     datos en el equipo — con red-primero para el
//	                     documento y caché de respaldo cuando no hay red
//	icon-*.png           íconos 192/512, variantes maskable y apple-touch-icon,
//	                     dibujados con la librería estándar (cero dependencias)
//
// La versión del caché es el hash del HTML final: publicar datos nuevos
// (task html) cambia el hash, el SW se actualiza solo, limpia los cachés
// anteriores y la pestaña abierta se recarga para mostrar los datos nuevos.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ---------- íconos: dibujados con la librería estándar ----------

// paleta del ícono = paleta del panel (dark + teal)
var (
	icoBG    = color.RGBA{R: 13, G: 17, B: 23, A: 255}    // #0d1117 fondo
	icoFG    = color.RGBA{R: 45, G: 212, B: 191, A: 255}  // #2dd4bf la M
	icoRiel  = color.RGBA{R: 139, G: 148, B: 158, A: 255} // #8b949e el riel
	icoBorde = color.RGBA{R: 48, G: 54, B: 61, A: 255}    // #30363d borde sutil
)

// blend compone source-over con cobertura a (0..1) sobre el píxel (x, y).
func blend(img *image.RGBA, x, y int, c color.RGBA, a float64) {
	i := img.PixOffset(x, y)
	sa := float64(c.A) / 255 * a // alpha efectiva del trazo
	da := float64(img.Pix[i+3]) / 255
	oa := sa + da*(1-sa)
	if oa <= 0 {
		return
	}
	src := [3]float64{float64(c.R), float64(c.G), float64(c.B)}
	for k := 0; k < 3; k++ {
		dc := float64(img.Pix[i+k])
		img.Pix[i+k] = uint8(math.Round((src[k]*sa + dc*da*(1-sa)) / oa))
	}
	img.Pix[i+3] = uint8(math.Round(oa * 255))
}

// fillCircle rellena un círculo con antialias de 1 px.
func fillCircle(img *image.RGBA, cx, cy, r float64, c color.RGBA) {
	b := img.Bounds()
	x0, x1 := int(cx-r-1), int(cx+r+1)
	y0, y1 := int(cy-r-1), int(cy+r+1)
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X-1 {
		x1 = b.Max.X - 1
	}
	if y1 > b.Max.Y-1 {
		y1 = b.Max.Y - 1
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			a := r - math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) + 0.5
			if a <= 0 {
				continue
			}
			if a > 1 {
				a = 1
			}
			blend(img, x, y, c, a)
		}
	}
}

// capsule dibuja un trazo grueso con extremos redondeados.
func capsule(img *image.RGBA, x1, y1, x2, y2, r float64, c color.RGBA) {
	d := math.Hypot(x2-x1, y2-y1)
	steps := int(d/(r*0.25)) + 2 // solapamiento generoso: sin huecos
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		fillCircle(img, x1+(x2-x1)*t, y1+(y2-y1)*t, r, c)
	}
}

// sdRoundRect: distancia con signo a un rectángulo redondeado (negativo dentro).
func sdRoundRect(px, py, cx, cy, hw, hh, r float64) float64 {
	qx := math.Abs(px-cx) - hw + r
	qy := math.Abs(py-cy) - hh + r
	return math.Min(math.Max(qx, qy), 0) + math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) - r
}

// fillRoundRect rellena un rectángulo redondeado con antialias (r=0 → cuadrado).
func fillRoundRect(img *image.RGBA, cx, cy, hw, hh, r float64, c color.RGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := 0.5 - sdRoundRect(float64(x)+0.5, float64(y)+0.5, cx, cy, hw, hh, r)
			if a <= 0 {
				continue
			}
			if a > 1 {
				a = 1
			}
			blend(img, x, y, c, a)
		}
	}
}

// strokeRoundRect traza el borde de un rectángulo redondeado con antialias.
func strokeRoundRect(img *image.RGBA, cx, cy, hw, hh, r, w float64, c color.RGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := w/2 - math.Abs(sdRoundRect(float64(x)+0.5, float64(y)+0.5, cx, cy, hw, hh, r)) + 0.5
			if a <= 0 {
				continue
			}
			if a > 1 {
				a = 1
			}
			blend(img, x, y, c, a)
		}
	}
}

// drawIcon genera el ícono de la app: una M geométrica (teal) sobre un riel,
// en tres modos:
//
//	regular:  esquinas redondeadas con fondo transparente (manifest "any")
//	maskable: fondo completo — el launcher recorta círculo/rombo/squircle
//	square:   cuadrado opaco (apple-touch-icon; iOS recorta solo)
func drawIcon(size int, modo string) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	s := float64(size)

	switch modo {
	case "regular":
		r := 0.2225 * s
		fillRoundRect(img, s/2, s/2, s/2-0.5, s/2-0.5, r, icoBG)
		strokeRoundRect(img, s/2, s/2, s/2-1, s/2-1, r, math.Max(2, s*0.012), icoBorde)
	default: // maskable | square: full-bleed
		fillRoundRect(img, s/2, s/2, s/2, s/2, 0, icoBG)
	}

	// contenido centrado en la zona segura según el modo
	escala := 0.92
	if modo == "maskable" {
		escala = 0.74 // círculo seguro de ~40% del borde
	} else if modo == "square" {
		escala = 0.88
	}
	p := func(ux, uy float64) (float64, float64) {
		return s/2 + (ux-0.5)*s*escala, s/2 + (uy-0.5)*s*escala
	}

	// M: trazos gruesos con caps redondeados
	const grosor = 0.083
	verts := [][2]float64{{0.24, 0.68}, {0.24, 0.315}, {0.50, 0.575}, {0.76, 0.315}, {0.76, 0.68}}
	for i := 0; i+1 < len(verts); i++ {
		x1, y1 := p(verts[i][0], verts[i][1])
		x2, y2 := p(verts[i+1][0], verts[i+1][1])
		capsule(img, x1, y1, x2, y2, grosor*s*escala/2, icoFG)
	}

	// riel bajo la M
	rx1, ry := p(0.30, 0.845)
	rx2, _ := p(0.70, 0.845)
	capsule(img, rx1, ry, rx2, ry, 0.024*s*escala/2, icoRiel)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		fail("no se pudo codificar el ícono %dpx: %v", size, err)
	}
	return buf.Bytes()
}

// ---------- manifest ----------

type manifestIcono struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

type webManifest struct {
	Name            string          `json:"name"`
	ShortName       string          `json:"short_name"`
	Description     string          `json:"description"`
	ID              string          `json:"id"`
	StartURL        string          `json:"start_url"`
	Scope           string          `json:"scope"`
	Display         string          `json:"display"`
	Orientation     string          `json:"orientation"`
	BackgroundColor string          `json:"background_color"`
	ThemeColor      string          `json:"theme_color"`
	Lang            string          `json:"lang"`
	Categories      []string        `json:"categories"`
	Icons           []manifestIcono `json:"icons"`
}

// ---------- service worker ----------

const swTemplate = `// merval service worker — generado por "merval --html"; no editar a mano.
//
// Los datos del panel viajan DENTRO del index.html, así que precachear el
// documento es guardar los datos localmente. Estrategia:
//   · navegación → red primero (datos frescos cuando hay conexión),
//     caché como respaldo cuando no la hay
//   · assets     → caché primero, revalidación en segundo plano
// La versión del caché es el hash del HTML generado: al publicar datos
// nuevos este archivo cambia, el SW se reinstala y limpia cachés viejos.
const VERSION = "__SWVERSION__";
const CACHE = "merval-" + VERSION;
const ASSETS = __SWASSETS__;

self.addEventListener("install", e => {
  e.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    // cada asset por separado: si un host no resuelve "./", el resto igual queda
    await Promise.all(ASSETS.map(a => cache.add(a).catch(() => {})));
    await self.skipWaiting();
  })());
});

self.addEventListener("activate", e => {
  e.waitUntil((async () => {
    for (const k of await caches.keys()) {
      if (k !== CACHE) await caches.delete(k);
    }
    await self.clients.claim();
  })());
});

self.addEventListener("fetch", e => {
  const req = e.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;

  // documento (navegación): red primero, caché sin conexión
  if (req.mode === "navigate" || (req.headers.get("accept") || "").includes("text/html")) {
    e.respondWith((async () => {
      try {
        const fresh = await fetch(req);
        if (fresh && fresh.ok) {
          try {
            const cache = await caches.open(CACHE);
            await cache.put("./index.html", fresh.clone());
            await cache.put(req, fresh.clone());
          } catch (_) { /* fallo al cachear: igual se devuelve la respuesta fresca */ }
        }
        return fresh;
      } catch (_) {
        const cache = await caches.open(CACHE);
        return (await cache.match(req)) ||
          (await cache.match("./index.html")) ||
          (await cache.match("./")) ||
          new Response("<h1>Merval sin conexión</h1><p>Aún no hay copia local del panel. Conéctate una vez y vuelve a intentarlo.</p>",
            { status: 503, headers: { "Content-Type": "text/html; charset=utf-8" } });
      }
    })());
    return;
  }

  // assets: caché primero; la red refresca el caché en segundo plano
  e.respondWith((async () => {
    const cache = await caches.open(CACHE);
    const hit = await cache.match(req, { ignoreSearch: true });
    const net = fetch(req).then(async res => {
      if (res && res.ok) {
        try { await cache.put(req, res.clone()); } catch (_) {}
      }
      return res;
    }).catch(() => null);
    if (hit) return hit;
    return (await net) || Response.error();
  })());
});
`

// ---------- generación ----------

// ogImage produce la imagen Open Graph/Twitter (1200×630) desde la foto
// fuente fotos/og.jpg (Estación El Sol, incrustada en el binario):
// recorte central, sin escalar. Si la fuente es menor al marco, va tal cual.
func ogImage() ([]byte, error) {
	raw, err := fotosFS.ReadFile("fotos/og.jpg")
	if err != nil {
		return nil, err
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	const W, H = 1200, 630
	b := img.Bounds()
	if b.Dx() < W || b.Dy() < H {
		return raw, nil
	}
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	si, ok := img.(subImager)
	if !ok {
		return raw, nil
	}
	x0 := b.Min.X + (b.Dx()-W)/2
	y0 := b.Min.Y + (b.Dy()-H)/2
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, si.SubImage(image.Rect(x0, y0, x0+W, y0+H)), &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func escribirArchivo(path string, contenido []byte) {
	if err := os.WriteFile(path, contenido, 0644); err != nil {
		fail("no se pudo escribir %s: %v", path, err)
	}
}

// generarPWA escribe en dir los assets de la PWA (manifest, service worker e
// íconos) y devuelve la cantidad de archivos escritos.
func generarPWA(dir string, d Data, htmlFinal []byte) int {
	// versión del caché = hash del HTML final (datos + plantilla)
	sum := sha256.Sum256(htmlFinal)
	version := hex.EncodeToString(sum[:6])

	man := webManifest{
		Name:            d.Linea.Nombre,
		ShortName:       "Merval",
		Description:     "Horarios, tarifas y planificador del Tren Limache-Puerto (Merval, Gran Valparaíso). Funciona sin conexión: los datos quedan guardados en el equipo.",
		ID:              "./",
		StartURL:        "./",
		Scope:           "./",
		Display:         "standalone",
		Orientation:     "any",
		BackgroundColor: "#0d1117",
		ThemeColor:      "#0d1117",
		Lang:            "es",
		Categories:      []string{"travel", "utilities", "navigation"},
		Icons: []manifestIcono{
			{Src: "./icon-192.png", Sizes: "192x192", Type: "image/png"},
			{Src: "./icon-512.png", Sizes: "512x512", Type: "image/png"},
			{Src: "./icon-maskable-192.png", Sizes: "192x192", Type: "image/png", Purpose: "maskable"},
			{Src: "./icon-maskable-512.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
		},
	}
	manJSON, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		fail("no se pudo serializar el manifest: %v", err)
	}
	manJSON = append(manJSON, '\n')

	sw := strings.Replace(swTemplate, "__SWVERSION__", version, 1)

	escritos := 0
	escribirArchivo(filepath.Join(dir, "manifest.json"), manJSON)
	escritos++
	iconos := []struct {
		nombre string
		size   int
		modo   string
	}{
		{"icon-192.png", 192, "regular"},
		{"icon-512.png", 512, "regular"},
		{"icon-maskable-192.png", 192, "maskable"},
		{"icon-maskable-512.png", 512, "maskable"},
		{"apple-touch-icon.png", 180, "square"},
	}
	for _, ic := range iconos {
		escribirArchivo(filepath.Join(dir, ic.nombre), drawIcon(ic.size, ic.modo))
		escritos++
	}

	// fotos de estaciones (embebidas en el binario) → dir/fotos/ + al caché del SW
	assets := []string{"./", "./index.html", "./manifest.json", "./sw.js",
		"./icon-192.png", "./icon-512.png", "./icon-maskable-192.png",
		"./icon-maskable-512.png", "./apple-touch-icon.png"}
	if entradas, err := fotosFS.ReadDir("fotos"); err == nil {
		for _, f := range entradas {
			// fotos.json (atribución) y og.jpg (fuente de la imagen OG) no se publican
			if f.IsDir() || f.Name() == "fotos.json" || f.Name() == "og.jpg" {
				continue
			}
			if raw, err := fotosFS.ReadFile("fotos/" + f.Name()); err == nil {
				if err := os.MkdirAll(filepath.Join(dir, "fotos"), 0755); err != nil {
					fail("no se pudo crear %s: %v", filepath.Join(dir, "fotos"), err)
				}
				escribirArchivo(filepath.Join(dir, "fotos", f.Name()), raw)
				escritos++
				assets = append(assets, "./fotos/"+f.Name())
			}
		}
	}
	// imagen Open Graph/Twitter (1200×630, desde fotos/og.jpg) + robots.txt + sitemap.xml
	if og, err := ogImage(); err == nil {
		escribirArchivo(filepath.Join(dir, "og-image.jpg"), og)
		escritos++
		assets = append(assets, "./og-image.jpg")
	}
	sitio := sitioDe(d)
	escribirArchivo(filepath.Join(dir, "robots.txt"),
		[]byte("User-agent: *\nAllow: /\n\nSitemap: "+sitio+"sitemap.xml\n"))
	escritos++
	escribirArchivo(filepath.Join(dir, "sitemap.xml"), []byte(
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
			"<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n"+
			"  <url>\n    <loc>"+sitio+"</loc>\n"+
			"    <lastmod>"+time.Now().Format("2006-01-02")+"</lastmod>\n"+
			"    <changefreq>weekly</changefreq>\n    <priority>1.0</priority>\n"+
			"  </url>\n</urlset>\n"))
	escritos++
	assets = append(assets, "./humans.txt")
	escribirArchivo(filepath.Join(dir, "humans.txt"), []byte(
		"/* TEAM */\n"+
			"Principal author: Ninjas.cl\n"+
			"Site: https://ninjas.cl\n"+
			"Location: Valparaíso, Chile\n"+
			"Date: 25 December 2026\n"+
			"\n"+
			"/* SITE */\n"+
			"Last update: "+time.Now().Format("2006-01-02")+"\n"+
			"Standards: HTML5, CSS3, JavaScript (vanilla, sin frameworks)\n"+
			"Components: PWA (Service Worker + Manifest), JSON embebido (go:embed)\n"+
			"Language: Spanish (Chile)\n"+
			"\n"+
			"/* TECHNOLOGY */\n"+
			"Backend: Go "+runtime.Version()+" (cero dependencias, stdlib only)\n"+
			"Frontend: HTML/CSS/JS vanilla, dark theme, responsive\n"+
			"PWA: Service Worker (caché offline, red-primero), Web App Manifest\n"+
			"Bridge: PHP (merval.php, puente CORS al RPC ms4 de EFE)\n"+
			"CLI: Go (merval, ejecutables multiplataforma: Linux, macOS, Windows)\n"+
			"Icons: dibujados con image/png (stdlib Go, sin assets binarios)\n"+
			"Photos: Wikimedia Commons (CC BY-SA) + Google Maps\n"+
			"Data: EFE ms4 API (RPC público, sin auth), OpenStreetMap, merval.json\n"+
			"SEO: Open Graph, Twitter Cards, JSON-LD, sitemap.xml, robots.txt\n"+
			"\n"+
			"/* THANKS */\n"+
			"EFE Trenes de Chile (servicio Merval Limache-Puerto)\n"+
			"Metro Valparaíso (RPC ms4, datos de tiempo real)\n"+
			"OpenStreetMap (coordenadas de estaciones y vías)\n"+
			"Wikimedia Commons (fotografías de estaciones)\n"+
			"navaja-chilena-HA (referencia del RPC ms4)\n"+
			"trenurbanovalparaiso.cl (tarifas de buses de combinación)\n"))
	escritos++

	assetsJSON, err := json.Marshal(assets)
	if err != nil {
		fail("no se pudo armar la lista de assets del SW: %v", err)
	}
	sw = strings.Replace(sw, "__SWASSETS__", string(assetsJSON), 1)
	escribirArchivo(filepath.Join(dir, "sw.js"), []byte(sw))
	escritos++

	return escritos
}
