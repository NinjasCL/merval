// merval service worker — generado por "merval --html"; no editar a mano.
//
// Los datos del panel viajan DENTRO del index.html, así que precachear el
// documento es guardar los datos localmente. Estrategia:
//   · navegación → red primero (datos frescos cuando hay conexión),
//     caché como respaldo cuando no la hay
//   · assets     → caché primero, revalidación en segundo plano
// La versión del caché es el hash del HTML generado: al publicar datos
// nuevos este archivo cambia, el SW se reinstala y limpia cachés viejos.
const VERSION = "3f566895b28a";
const CACHE = "merval-" + VERSION;
const ASSETS = ["./","./index.html","./manifest.json","./sw.js","./icon-192.png","./icon-512.png","./icon-maskable-192.png","./icon-maskable-512.png","./apple-touch-icon.png","./fotos/baron.jpg","./fotos/bellavista.jpg","./fotos/chorrillos.jpg","./fotos/elbelloto.jpg","./fotos/elsalto.jpg","./fotos/elsol.jpg","./fotos/francia.jpg","./fotos/hospital.jpg","./fotos/laconcepcion.jpg","./fotos/lasamericas.jpg","./fotos/limache.jpg","./fotos/miramar.jpg","./fotos/penablanca.jpg","./fotos/portales.jpg","./fotos/puerto.jpg","./fotos/quilpue.jpg","./fotos/recreo.jpg","./fotos/sargentoaldea.jpg","./fotos/valencia.jpg","./fotos/villaalemana.jpg","./fotos/vinadelmar.jpg","./og-image.jpg","./humans.txt"];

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
