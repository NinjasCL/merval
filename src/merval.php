<?php
// merval.php — puente CORS al RPC de tiempo real del Merval (ms4, EFE).
//
// Por qué: el panel (https://ninjascl.github.io/merval/) consulta los próximos
// trenes reales por estación a
//   https://ms4.metrovalparaiso.cl/?arg={"idOrigen":N,"idDestino":M}
// (la API pública que usa la app oficial, sin autenticación). Ese servidor NO
// envía cabeceras CORS, así que el navegador no puede leer la respuesta. Este
// archivo, desplegado en https://ninjas.cl/merval/merval.php, hace de puente:
// valida la consulta, mapea los ids de merval.json (1-21) a los de ms4 (1-20),
// parcela las llamadas, cachea en disco y agrega CORS. Solo acepta llamadas
// desde ninjascl.github.io (el panel) o ninjas.cl: cualquier otro host —o una
// llamada sin Origin/Referer, p. ej. curl directo— recibe 403 NO AUTORIZADO
// (localhost va comentado dentro, para desarrollo).
// CORS habilitado para esos mismos orígenes.
//
// Interfaz idéntica a ms4 (el panel solo cambia el host en la cadena de fetch):
//   GET https://ninjas.cl/merval/merval.php?arg={"idOrigen":14,"idDestino":1}
// Respuesta: el JSON de ms4 sin alterar ({status:"OK",object:{servicios:[…]},…}).
// Errores (JSON): 400 arg inválido · 405 método · 429 límite por IP / cupo global · 502 EFE no respondió, devolvió un error o services de otra dirección.
//
// Cortesía con los servidores (misma filosofía que merval --sync):
//   · caché de disco de 45/120 s por par de estaciones — varios usuarios
//     sincronizando la misma estación = un solo golpe a EFE;
//   · parcelado: al menos MS4_PAUSA_MS entre llamadas a EFE (lock de archivo)
//     y tope global de MS4_MAX_MIN consultas upstream por minuto;
//   · límite opcional de RATE_MAX consultas por IP por minuto;
//   · timeouts cortos (8 s de conexión, 15 s total).
//
// Requiere PHP ≥ 7.4 con ext-curl. Sin dependencias, un solo archivo.

// ---------- configuración ----------

const MS4_URL   = 'https://ms4.metrovalparaiso.cl/?arg=';
const MS4_UA    = 'okhttp/4.9.2';   // UA de la app EFE v1.26.7 (como --sync)
const CACHE_TTL = 120;              // segundos; EFE no actualiza más rápido que ~2 min
const CACHE_TTL_CERCANO = 45;       // segundos; «cercano» = tren partiendo: caché corta
const RATE_MAX  = 120;              // consultas por IP por minuto; 0 desactiva.
                                    // una carga completa del panel son 42 (21 estaciones × 2 direcciones)
const MS4_PAUSA_MS   = 250;         // pausa mínima entre llamadas upstream a EFE
const MS4_MAX_MIN    = 150;         // tope global de llamadas upstream por minuto (todos los IPs)

/** Mapeo de ids: merval.json tiene 21 estaciones (1=Puerto … 21=Limache), pero
 *  el RPC ms4 de EFE solo acepta idOrigen 1-20 (20=Limache, 19≈Peñablanca:
 *  el salto 19→20 reproduce los ~12 min Peñablanca→Limache). Un idOrigen=21
 *  devuelve siempre HTTP 200 con {"status":2,"message":"COD-100..."}.
 *  Se verifica empíricamente en ms4: idDestino 20 y 21 son equivalentes
 *  (dirección hacia Limache), 1 es hacia Puerto. */
function id_origen_ms4(int $apiId): int
{
    return $apiId >= 20 ? $apiId - 1 : $apiId;
}

function id_destino_ms4(int $destino): int
{
    return $destino >= 20 ? 20 : 1;
}

/** TTL de caché para un cuerpo de respuesta: si contiene «cercano» el tren
 *  está partiendo y el dato es efímero (45 s); con «N minutos» (N≥2, estable)
 *  el dato no cambia por ~2 min (120 s). */
function cache_ttl_para(string $cuerpo): int
{
    return strpos($cuerpo, '"cercano"') !== false ? CACHE_TTL_CERCANO : CACHE_TTL;
}

/** Verifica que los servicios devueltos correspondan a la dirección pedida.
 *  Ms4 puede responder HTTP 200 con un cuerpo de la otra dirección (p. ej.
 *  «Hasta Limache» para idDestino=1); esos datos NO se cachean ni se entregan:
 *  mejor fallar y que el panel use su estimación local que duplicar un sentido. */
function direccion_valida(array $j, int $d): bool
{
    $servicios = $j['object']['servicios'] ?? null;
    if (!is_array($servicios)) return false;
    foreach ($servicios as $s) {
        $hasta = strtolower((string) ($s['hasta'] ?? ''));
        if ($d === 1) {
            if (strpos($hasta, 'puerto') === false) return false;
        } else {
            if (strpos($hasta, 'limache') === false && strpos($hasta, 'sargento aldea') === false) return false;
        }
    }
    return true;
}

/** Control de acceso: solo llamadas desde ninjascl.github.io (el panel) o
 *  ninjas.cl. El navegador envía Origin en todo fetch cruzado y Referer en el
 *  resto; sin ninguna de las dos, o desde otro host, no se responde. */
function origen_permitido(string $origen, string $referer): bool
{
    static $hosts = ['ninjascl.github.io', 'ninjas.cl', 'www.ninjas.cl'];
    foreach ([$origen, $referer] as $url) {
        $host = $url !== '' ? strtolower((string) parse_url($url, PHP_URL_HOST)) : '';
        if ($host === '') {
            continue;
        }
        if (in_array($host, $hosts, true)) {
            return true;
        }
        // desarrollo local: descomentar para permitir pruebas del panel servido
        // desde localhost (cualquier puerto) contra este puente en producción
        // if ($host === 'localhost' || $host === '127.0.0.1' || $host === '::1') {
        //     return true;
        // }
    }
    return false;
}

// ---------- helpers ----------

function json_salida(int $codigo, array $datos): void
{
    http_response_code($codigo);
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode($datos, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    exit;
}

/** Directorio para caché/contadores: cache/ junto al script si se puede escribir, si no el tmp del sistema. */
function dir_disco(): ?string
{
    foreach ([__DIR__ . '/cache', sys_get_temp_dir()] as $dir) {
        $dir = rtrim($dir, '/');
        if (is_dir($dir)) {
            if (is_writable($dir)) return $dir;
        } elseif (@mkdir($dir, 0755, true)) {
            return $dir;
        }
    }
    return null;
}

/** Lee la respuesta en caché para un par de estaciones (null si no hay o expiró
 *  según el TTL dinámico: 45 s si el cuerpo contiene «cercano», 120 s si no). */
function cache_leer(int $o, int $d, bool &$hit): ?string
{
    $hit = false;
    $dir = dir_disco();
    if ($dir === null) return null;
    $f = $dir . '/ms4-' . $o . '-' . $d . '.json';
    if (!is_file($f)) return null;
    $raw = file_get_contents($f) ?: null;
    if ($raw === null) return null;
    if (time() - filemtime($f) > cache_ttl_para($raw)) return null; // TTL dinámico
    $hit = true;
    return $raw;
}

function cache_guardar(int $o, int $d, string $cuerpo): void
{
    $dir = dir_disco();
    if ($dir !== null) {
        @file_put_contents($dir . '/ms4-' . $o . '-' . $d . '.json', $cuerpo);
    }
}

/** Límite simple por IP por minuto (archivo de contador). La caché ya protege a EFE; esto frena a un cliente abusivo. */
function rate_limit_ok(): bool
{
    if (RATE_MAX <= 0) return true;
    $dir = dir_disco();
    if ($dir === null) return true;
    $ip  = $_SERVER['REMOTE_ADDR'] ?? 'desconocida';
    $f   = $dir . '/rl-' . md5($ip) . '-' . date('YmdHi') . '.txt';
    $n   = is_file($f) ? (int) file_get_contents($f) : 0;
    @file_put_contents($f, (string) ($n + 1));
    if ($n === 0 && mt_rand(0, 50) === 0) {           // limpieza oportunista
        foreach (glob($dir . '/rl-*.txt') ?: [] as $viejo) {
            if (filemtime($viejo) < time() - 120) @unlink($viejo);
        }
    }
    return $n < RATE_MAX;
}

/** Parcelado: garantiza al menos MS4_PAUSA_MS entre el inicio de dos consultas
 *  upstream a EFE, aunque lleguen varias a la vez (pestañas o usuarios). El lock
 *  se suelta antes del curl para no encolar la respuesta completa. */
function pausar_ms4(): void
{
    $dir = dir_disco();
    if ($dir === null) return;
    $fh = @fopen($dir . '/ms4-ultimo.txt', 'c+');
    if ($fh === false) return;
    if (flock($fh, LOCK_EX)) {
        $ultimo = (float) @fread($fh, 64);
        $espera = MS4_PAUSA_MS - (int) ((microtime(true) - $ultimo) * 1000);
        if ($espera > 0) usleep($espera * 1000);
        rewind($fh);
        ftruncate($fh, 0);
        fwrite($fh, (string) microtime(true));
        fflush($fh);
        flock($fh, LOCK_UN);
    }
    fclose($fh);
}

/** Tope global de llamadas upstream por minuto (todos los IPs). La caché de
 *  disco ya absorbe las repeticiones; esto frena picos simultáneos de usuarios. */
function cupo_ms4_ok(): bool
{
    if (MS4_MAX_MIN <= 0) return true;
    $dir = dir_disco();
    if ($dir === null) return true;
    $f = $dir . '/ms4-cupo-' . date('YmdHi') . '.txt';
    $fh = @fopen($f, 'c+');
    if ($fh === false) return true;
    if (!flock($fh, LOCK_EX)) { fclose($fh); return true; }
    $n = (int) trim((string) @fread($fh, 32));
    rewind($fh);
    ftruncate($fh, 0);
    fwrite($fh, (string) ($n + 1));
    fflush($fh);
    flock($fh, LOCK_UN);
    fclose($fh);
    if ($n === 0 && mt_rand(0, 50) === 0) {
        foreach (glob($dir . '/ms4-cupo-*.txt') ?: [] as $viejo) {
            if (filemtime($viejo) < time() - 120) @unlink($viejo);
        }
    }
    return $n < MS4_MAX_MIN;
}

/** Reenvía la consulta a ms4 (validada, mapeada y reconstruida, nunca tal cual llega). */
function pedir_ms4(int $o, int $d): array
{
    $arg = json_encode(['idOrigen' => $o, 'idDestino' => $d]);   // {"idOrigen":14,"idDestino":1}
    $ch  = curl_init(MS4_URL . rawurlencode($arg));
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 8,
        CURLOPT_TIMEOUT        => 15,
        CURLOPT_USERAGENT      => MS4_UA,
        CURLOPT_HTTPHEADER     => ['Accept: application/json'],
        CURLOPT_SSL_VERIFYPEER => true,   // siempre con verificación: es un puente, no un proxy abierto
        CURLOPT_SSL_VERIFYHOST => 2,
        // Nota (de la ingeniería inversa, ver efe.md / navaja-chilena): ms4 sirve
        // una cadena de certificados incompleta (falta el intermedio de
        // GlobalSign). Si el hosting falla con "unable to get local issuer
        // certificate", descomentar y apuntar a un bundle CA que lo incluya:
        // CURLOPT_CAINFO => __DIR__ . '/cacert-ms4.pem',
    ]);
    $cuerpo = curl_exec($ch);
    $http   = (int) curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $error  = curl_errno($ch) ? curl_error($ch) : '';
    // sin curl_close(): no-op desde PHP 8.0 y deprecated en 8.5 (imprimiría un
    // aviso que corrompería el JSON de salida)
    return [$cuerpo, $http, $error];
}

// ---------- flujo ----------

// acceso primero: solo el panel (ninjascl.github.io) o ninjas.cl; cualquier
// otro host (o sin Origin/Referer, como un curl directo) no se atiende.
$origen  = $_SERVER['HTTP_ORIGIN'] ?? '';
$referer = $_SERVER['HTTP_REFERER'] ?? '';
if (!origen_permitido($origen, $referer)) {
    http_response_code(403);
    die("NO AUTORIZADO");
}

$metodo = $_SERVER['REQUEST_METHOD'] ?? 'GET';

// CORS (solo orígenes permitidos): la cabecera se refleja exacta y va en TODAS
// las respuestas que siguen (datos, errores y preflight).
if ($origen !== '') {
    header('Access-Control-Allow-Origin: ' . $origen);
}
header('Vary: Origin');
if ($metodo === 'OPTIONS') {          // preflight (el panel no lo necesita: GET simple + Accept; por robustez)
    header('Access-Control-Allow-Methods: GET');
    header('Access-Control-Allow-Headers: Accept');
    header('Access-Control-Max-Age: 86400');
    exit;
}
if ($metodo !== 'GET') {
    json_salida(405, ['error' => 'solo GET']);
}

// Validación estricta del arg: ids 1-21, nada más (evita proxy abierto/SSRF).
$arg = $_GET['arg'] ?? '';
$par = $arg !== '' ? json_decode($arg, true) : null;
$id_ok = function ($x) {
    return (is_int($x) || (is_string($x) && ctype_digit($x))) && (int) $x >= 1 && (int) $x <= 21;
};
if (!is_array($par) || count($par) !== 2
    || !isset($par['idOrigen'], $par['idDestino'])
    || !$id_ok($par['idOrigen']) || !$id_ok($par['idDestino'])) {
    json_salida(400, ['error' => 'arg inválido: usar {"idOrigen":1-21,"idDestino":1-21}']);
}
$o = id_origen_ms4((int) $par['idOrigen']);
$d = id_destino_ms4((int) $par['idDestino']);

// caché → ms4 → respuesta tal cual (los errores de EFE nunca se cachean)
$hit   = false;
$cuerpo = cache_leer($o, $d, $hit);
if ($cuerpo === null) {
    if (!rate_limit_ok()) {
        json_salida(429, ['error' => 'demasiadas consultas; reintenta en un minuto']);
    }
    if (!cupo_ms4_ok()) {
        json_salida(429, ['error' => 'cupo de consultas a EFE agotado; reintenta en un minuto']);
    }
    pausar_ms4();
    [$cuerpo, $http, $error] = pedir_ms4($o, $d);
    if ($cuerpo === false || $http !== 200) {
        json_salida(502, ['error' => 'EFE no respondió', 'detalle' => $error !== '' ? $error : 'HTTP ' . $http]);
    }
    $cuerpo = (string) $cuerpo;
    $j = json_decode($cuerpo, true);
    if (!is_array($j) || !isset($j['object']['servicios']) || !is_array($j['object']['servicios'])) {
        $msg = is_array($j) && is_string($j['message'] ?? null) ? $j['message']
            : (is_array($j) && is_string($j['message']['notice'] ?? null) ? $j['message']['notice'] : 'respuesta sin servicios');
        json_salida(502, ['error' => 'EFE devolvió un error', 'detalle' => $msg]);
    }
    if (!direccion_valida($j, $d)) {
        json_salida(502, ['error' => 'EFE devolvió servicios de otra dirección', 'detalle' => 'se esperaba ' . ($d === 1 ? 'Hasta Puerto' : 'Hasta Limache')]);
    }
    cache_guardar($o, $d, $cuerpo);
}

header('Content-Type: application/json; charset=utf-8');
header('Cache-Control: public, max-age=' . cache_ttl_para($cuerpo)); // dinámico: 45 o 120 s
header('X-Merval-Cache: ' . ($hit ? 'HIT' : 'MISS'));
echo $cuerpo;
