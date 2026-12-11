<?php
declare(strict_types=1);

/*
 * Steam Buff 扩展安装器服务端共享配置与工具
 *
 * 提供常量、JSON 响应、清单读写、同步锁/日志、CRX/Omaha 解析、
 * 暂存目录以及阿里云 OSS PutObject（public-read）
 */

const SCHEMA_VERSION = 1;
const MAX_PACKAGE_BYTES = 268435456;
const MAX_MANIFEST_BYTES = 4194304;
const MAX_INSTALLER_BYTES = 65536;
const MAX_SYNC_LOG_BYTES = 4194304;
const REQUEST_USER_AGENT = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36';
const CHROME_EXTENSION_ID = 'ekaicaobihplkkhhkcpommlnijmkinjm';
const EDGE_EXTENSION_ID = 'pimeldjpjjcnbdkljfimlbandbahpgjn';
const CHROME_UPDATE_URL = 'https://clients2.google.com/service/update2/crx';
const EDGE_UPDATE_URL = 'https://edge.microsoft.com/extensionwebstorebase/v1/crx';

function installerConfig(): array
{
    static $config = null;
    if ($config !== null) {
        return $config;
    }
    $defaults = [
        'oss' => [
            'endpoint' => '',
            'bucket' => '',
            'access_key_id' => '',
            'access_key_secret' => '',
            'public_base_url' => '',
            'object_prefix' => 'extension-installer/',
        ],
    ];
    $local = __DIR__ . DIRECTORY_SEPARATOR . 'config.local.php';
    if (is_file($local)) {
        $overrides = require $local;
        if (!is_array($overrides)) {
            throw new RuntimeException('config.local.php 必须返回数组');
        }
        $defaults = array_replace_recursive($defaults, $overrides);
    }
    return $config = $defaults;
}

function sendSecurityHeaders(): void
{
    header('X-Content-Type-Options: nosniff');
    header('Cache-Control: no-store');
}

function respondJson(array $payload, int $status = 200): never
{
    http_response_code($status);
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode($payload, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
    exit;
}

function respondError(int $status, string $message): never
{
    respondJson(['error' => ['code' => $status, 'message' => $message]], $status);
}

function isDirectHttpScript(string $scriptFile): bool
{
    $script = $_SERVER['SCRIPT_FILENAME'] ?? '';
    if ($script === '') {
        return false;
    }
    $a = realpath($script);
    $b = realpath($scriptFile);
    return $a !== false && $b !== false && strcasecmp($a, $b) === 0;
}

function dataDirectory(): string
{
    if (isset($GLOBALS['INSTALLER_DATA_DIR']) && is_string($GLOBALS['INSTALLER_DATA_DIR']) && $GLOBALS['INSTALLER_DATA_DIR'] !== '') {
        return $GLOBALS['INSTALLER_DATA_DIR'];
    }
    return __DIR__ . DIRECTORY_SEPARATOR . 'data';
}

function ensureDataDirectory(): void
{
    if (!is_dir(dataDirectory()) && !mkdir(dataDirectory(), 0755, true) && !is_dir(dataDirectory())) {
        throw new RuntimeException('无法创建发布目录');
    }
}

function stagingDirectory(string $target): string
{
    if (!in_array($target, ['chrome', 'edge'], true)) {
        throw new RuntimeException('不支持的暂存目标');
    }
    return dataDirectory() . DIRECTORY_SEPARATOR . 'tmp' . DIRECTORY_SEPARATOR . $target;
}

function stagingPackagePath(string $target): string
{
    return stagingDirectory($target) . DIRECTORY_SEPARATOR . 'extension.crx';
}

function stagingMetaPath(string $target): string
{
    return stagingDirectory($target) . DIRECTORY_SEPARATOR . 'meta.json';
}

function ensureStagingDirectory(string $target): void
{
    $directory = stagingDirectory($target);
    if (!is_dir($directory) && !mkdir($directory, 0755, true) && !is_dir($directory)) {
        throw new RuntimeException(sprintf('无法创建 %s 暂存目录', $target));
    }
}

function cleanStaging(?string $target = null): void
{
    $failures = [];
    $targets = $target === null ? ['chrome', 'edge'] : [$target];
    foreach ($targets as $name) {
        if (!in_array($name, ['chrome', 'edge'], true)) {
            continue;
        }
        $directory = stagingDirectory($name);
        if (!is_dir($directory)) {
            continue;
        }
        $files = @scandir($directory);
        if ($files === false) {
            $failures[] = $name . '/';
            continue;
        }
        // 只回收暂存写入器产生的包、元数据和中断留下的 .part
        foreach ($files as $file) {
            if (preg_match('/^(?:extension\.crx|meta\.json)(?:\.[0-9a-f]{16}\.part)?$/D', $file) === 1) {
                if (!@unlink($directory . DIRECTORY_SEPARATOR . $file)) {
                    $failures[] = $name . '/' . $file;
                }
            }
        }
        if (!removeEmptyStagingDirectory($directory)) {
            $failures[] = $name . '/';
        }
    }
    $tmpRoot = dataDirectory() . DIRECTORY_SEPARATOR . 'tmp';
    if ($target === null && is_dir($tmpRoot) && !removeEmptyStagingDirectory($tmpRoot)) {
        $failures[] = 'tmp/';
    }
    if ($failures !== []) {
        throw new RuntimeException('无法清理发布暂存：' . implode('、', $failures));
    }
}

function removeEmptyStagingDirectory(string $directory): bool
{
    $entries = @scandir($directory);
    return $entries !== false && (count($entries) > 2 || @rmdir($directory));
}

// 临时清理的失败交给现有 PHP 错误日志，保留调用方原本的结果
function removeTemporaryFile(string $path): void
{
    if (!@unlink($path)) {
        $failure = error_get_last();
        error_log('[steam-buff] 无法清理临时文件 ' . $path . '：' . ($failure['message'] ?? 'unlink 失败'));
    }
}

function appendSyncLog(string $message): void
{
    $handle = null;
    try {
        ensureDataDirectory();
        $path = dataDirectory() . DIRECTORY_SEPARATOR . 'sync.log';
        $handle = fopen($path, 'c+b');
        if ($handle === false || !flock($handle, LOCK_EX)) {
            throw new RuntimeException('无法打开同步日志');
        }
        $line = '[' . gmdate('c') . '] ' . str_replace(["\r", "\n"], ' ', $message) . PHP_EOL;
        if (fseek($handle, 0, SEEK_END) !== 0) {
            throw new RuntimeException('无法定位同步日志');
        }
        $size = ftell($handle);
        if ($size === false) {
            throw new RuntimeException('无法读取同步日志大小');
        }
        if ($size + strlen($line) > MAX_SYNC_LOG_BYTES) {
            if (!ftruncate($handle, 0) || fseek($handle, 0, SEEK_SET) !== 0) {
                throw new RuntimeException('无法滚动同步日志');
            }
        }
        if (fwrite($handle, $line) !== strlen($line) || !fflush($handle)) {
            throw new RuntimeException('无法写入同步日志');
        }
    } catch (Throwable $error) {
        error_log('[steam-buff] sync log write failed: ' . $error->getMessage());
    } finally {
        if (is_resource($handle)) {
            flock($handle, LOCK_UN);
            fclose($handle);
        }
    }
}

final class StagingBusy extends RuntimeException
{
}

function syncLock(): mixed
{
    ensureDataDirectory();
    $handle = fopen(dataDirectory() . DIRECTORY_SEPARATOR . 'sync.lock', 'c+b');
    if ($handle === false) {
        throw new RuntimeException('无法打开发布锁');
    }
    if (!flock($handle, LOCK_EX | LOCK_NB, $wouldBlock)) {
        fclose($handle);
        if ($wouldBlock) {
            throw new StagingBusy('同步正在进行，请稍后重试');
        }
        throw new RuntimeException('无法取得发布暂存锁');
    }
    return $handle;
}

// 调用方持有此锁期间才能读取和改写共用暂存包及元数据
function withStagingLock(callable $action): mixed
{
    $lock = syncLock();
    try {
        return $action();
    } finally {
        flock($lock, LOCK_UN);
        fclose($lock);
    }
}

function readManifest(): array
{
    try {
        $manifest = readStoredManifest();
    } catch (RuntimeException $error) {
        respondError(503, $error->getMessage());
    }
    if ($manifest === null) {
        respondError(503, '发布清单尚未部署');
    }
    return $manifest;
}

function readInstallerRelease(): array
{
    try {
        $info = readStoredInstallerRelease();
    } catch (RuntimeException $error) {
        respondError(503, $error->getMessage());
    }
    if ($info === null) {
        respondError(503, '安装器版本信息尚未部署');
    }
    return $info;
}

function readStoredInstallerRelease(): ?array
{
    $path = dataDirectory() . DIRECTORY_SEPARATOR . 'installer.json';
    if (!is_file($path)) {
        return null;
    }
    $content = file_get_contents($path);
    if ($content === false || strlen($content) > MAX_INSTALLER_BYTES) {
        throw new RuntimeException('安装器版本信息不可读');
    }
    try {
        $info = json_decode($content, true, 16, JSON_THROW_ON_ERROR);
    } catch (JsonException $error) {
        throw new RuntimeException('安装器版本信息格式无效', 0, $error);
    }
    validateInstallerRelease($info);
    return $info;
}

function readStoredManifest(): ?array
{
    $path = dataDirectory() . DIRECTORY_SEPARATOR . 'manifest.json';
    if (!is_file($path)) {
        return null;
    }
    $content = file_get_contents($path);
    if ($content === false || strlen($content) > MAX_MANIFEST_BYTES) {
        throw new RuntimeException('发布清单不可读');
    }
    try {
        $manifest = json_decode($content, true, 16, JSON_THROW_ON_ERROR);
    } catch (JsonException $error) {
        throw new RuntimeException('发布清单格式无效', 0, $error);
    }
    validateReleaseManifest($manifest);
    return $manifest;
}

function writeManifestAtomically(array $manifest): void
{
    validateReleaseManifest($manifest);
    ensureDataDirectory();
    $manifestPath = dataDirectory() . DIRECTORY_SEPARATOR . 'manifest.json';
    $temporary = $manifestPath . '.' . bin2hex(random_bytes(8)) . '.tmp';
    $encoded = json_encode($manifest, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR) . PHP_EOL;
    if (file_put_contents($temporary, $encoded, LOCK_EX) === false || !rename($temporary, $manifestPath)) {
        removeTemporaryFile($temporary);
        throw new RuntimeException('无法原子发布版本清单');
    }
}

function validateHttpsDownloadUrl(mixed $download): bool
{
    if (!is_string($download) || !filter_var($download, FILTER_VALIDATE_URL)) {
        return false;
    }
    $parts = parse_url($download);
    if (($parts['scheme'] ?? null) !== 'https') {
        return false;
    }
    // Go 的 URL 解析器会拒绝这些字段中残缺的百分号转义
    foreach (['path', 'fragment', 'user', 'pass'] as $field) {
        if (isset($parts[$field]) && preg_match('/%(?![0-9a-f]{2})/i', $parts[$field]) === 1) {
            return false;
        }
    }
    return true;
}

function validatePackageEntry(string $target, mixed $entry): void
{
    if (!is_array($entry)) {
        throw new RuntimeException(sprintf('%s 发布清单条目无效', $target));
    }
    $version = $entry['version'] ?? null;
    $expectedId = $target === 'edge' ? EDGE_EXTENSION_ID : CHROME_EXTENSION_ID;
    if (!is_string($version) || !validateVersion($version) || ($entry['extension_id'] ?? null) !== $expectedId || ($entry['package_kind'] ?? null) !== 'crx') {
        throw new RuntimeException(sprintf('%s 发布清单条目无效', $target));
    }
    if ($target === 'steam') {
        if (($entry['package_target'] ?? null) !== 'chrome' || array_key_exists('download', $entry)) {
            throw new RuntimeException('steam 发布清单条目无效');
        }
        return;
    }
    if (!is_string($entry['sha256'] ?? null) || preg_match('/\A[a-f0-9]{64}\z/i', $entry['sha256']) !== 1 || !is_int($entry['size'] ?? null) || $entry['size'] <= 0 || $entry['size'] > MAX_PACKAGE_BYTES) {
        throw new RuntimeException(sprintf('%s 发布清单条目无效', $target));
    }
    if (!validateHttpsDownloadUrl($entry['download'] ?? null)) {
        throw new RuntimeException(sprintf('%s 下载地址必须是 HTTPS URL', $target));
    }
}

function validateReleaseManifest(mixed $manifest): void
{
    if (!is_array($manifest) || ($manifest['schema_version'] ?? null) !== SCHEMA_VERSION || !is_string($manifest['published_at'] ?? null) || !is_array($manifest['latest'] ?? null)) {
        throw new RuntimeException('发布清单契约无效');
    }
    if ($manifest['published_at'] === '') {
        throw new RuntimeException('发布清单缺少 published_at');
    }
    foreach (['chrome', 'edge', 'steam'] as $target) {
        validatePackageEntry($target, $manifest['latest'][$target] ?? null);
    }
    if ($manifest['latest']['steam']['version'] !== $manifest['latest']['chrome']['version']) {
        throw new RuntimeException('steam 目标必须复用 chrome 包');
    }
}

function validateInstallerRelease(mixed $info): void
{
    if (!is_array($info) || !is_string($info['version'] ?? null) || !validateVersion($info['version'])) {
        throw new RuntimeException('安装器版本信息无效');
    }
    if (!validateHttpsDownloadUrl($info['download'] ?? null)) {
        throw new RuntimeException('安装器下载地址必须是 HTTPS URL');
    }
    if (parse_url((string)$info['download'], PHP_URL_HOST) !== 'www.sucaijun.com') {
        throw new RuntimeException('安装器下载地址必须是官网 HTTPS 页面');
    }
}

function validateVersion(string $version): bool
{
    if (preg_match('/\A[0-9]+(?:\.[0-9]+){0,3}\z/', $version) !== 1) {
        return false;
    }
    foreach (explode('.', $version) as $part) {
        if ((int)$part > 65535) {
            return false;
        }
    }
    return true;
}

function comparePackageVersions(string $left, string $right): int
{
    // Edge 更新清单的 1.1.0.0 与包内 1.1.0 表示同一版本
    if (!validateVersion($left) || !validateVersion($right)) {
        throw new RuntimeException('扩展版本格式无效');
    }
    return version_compare(
        implode('.', array_pad(explode('.', $left), 4, '0')),
        implode('.', array_pad(explode('.', $right), 4, '0'))
    );
}

function officialUpdateRequest(string $target, string $currentVersion): string
{
    $id = match ($target) {
        'chrome' => CHROME_EXTENSION_ID,
        'edge' => EDGE_EXTENSION_ID,
        default => throw new RuntimeException('不支持的官方包目标'),
    };
    if (!validateVersion($currentVersion)) {
        throw new RuntimeException('本地包版本无效');
    }
    $query = http_build_query([
        'os' => 'win', 'arch' => 'x64', 'prod' => 'chromecrx',
        'prodversion' => '140.0.0.0', 'acceptformat' => 'crx3',
        'x' => 'id=' . $id . '&v=' . $currentVersion . '&uc',
    ], '', '&', PHP_QUERY_RFC3986);
    return ($target === 'chrome' ? CHROME_UPDATE_URL : EDGE_UPDATE_URL) . '?' . $query;
}

function fetchOfficialUpdateMetadata(string $target, string $currentVersion): ?array
{
    if (!function_exists('curl_init')) {
        throw new RuntimeException('PHP cURL 扩展未启用');
    }
    $body = '';
    $curl = curl_init(officialUpdateRequest($target, $currentVersion));
    if ($curl === false) {
        throw new RuntimeException('无法初始化官方版本查询');
    }
    curl_setopt_array($curl, [
        CURLOPT_FOLLOWLOCATION => true, CURLOPT_MAXREDIRS => 3,
        CURLOPT_PROTOCOLS => CURLPROTO_HTTPS, CURLOPT_REDIR_PROTOCOLS => CURLPROTO_HTTPS,
        CURLOPT_CONNECTTIMEOUT => 15, CURLOPT_TIMEOUT => 30,
        CURLOPT_USERAGENT => REQUEST_USER_AGENT,
        CURLOPT_HTTPHEADER => ['Accept: text/xml, application/xml'],
        CURLOPT_WRITEFUNCTION => static function ($handle, string $chunk) use (&$body): int {
            if (strlen($body) + strlen($chunk) > MAX_MANIFEST_BYTES) {
                return 0;
            }
            $body .= $chunk;
            return strlen($chunk);
        },
    ]);
    $result = curl_exec($curl);
    $status = (int)curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
    $curlError = curl_error($curl);
    curl_close($curl);
    if ($result === false || $status !== 200) {
        $detail = $curlError !== '' ? '：' . $curlError : '';
        throw new RuntimeException(sprintf('%s 官方版本查询失败（HTTP %d）%s', $target, $status, $detail));
    }
    return parseOfficialUpdateMetadata($target, $body);
}

// Omaha XML 中 noupdate 无版本或下载地址；只有有效的更新记录才返回元数据
function parseOfficialUpdateMetadata(string $target, string $xml): ?array
{
    if (!class_exists('DOMDocument')) {
        throw new RuntimeException('PHP DOM 扩展未启用');
    }
    $expectedId = match ($target) {
        'chrome' => CHROME_EXTENSION_ID,
        'edge' => EDGE_EXTENSION_ID,
        default => throw new RuntimeException('不支持的官方包目标'),
    };
    $document = new DOMDocument();
    $previous = libxml_use_internal_errors(true);
    try {
        if ($xml === '' || strlen($xml) > MAX_MANIFEST_BYTES || !$document->loadXML($xml, LIBXML_NONET | LIBXML_NOBLANKS) || $document->doctype !== null) {
            throw new RuntimeException(sprintf('%s 官方版本响应格式无效', $target));
        }
        $root = $document->documentElement;
        if (!$root || $root->namespaceURI !== 'http://www.google.com/update2/response' || $root->localName !== 'gupdate' || $root->getAttribute('protocol') !== '2.0') {
            throw new RuntimeException(sprintf('%s 官方版本响应协议无效', $target));
        }
        $xpath = new DOMXPath($document);
        $xpath->registerNamespace('u', 'http://www.google.com/update2/response');
        $apps = $xpath->query('/u:gupdate/u:app');
        if ($apps === false || $apps->length !== 1 || $apps->item(0)->getAttribute('appid') !== $expectedId) {
            throw new RuntimeException(sprintf('%s 官方版本响应目标无效', $target));
        }
        $app = $apps->item(0);
        if ($app->hasAttribute('status') && $app->getAttribute('status') !== 'ok') {
            throw new RuntimeException(sprintf('%s 官方版本查询返回应用错误', $target));
        }
        $checks = $xpath->query('u:updatecheck', $app);
        if ($checks === false || $checks->length !== 1) {
            throw new RuntimeException(sprintf('%s 官方版本响应缺少更新检查', $target));
        }
        $check = $checks->item(0);
        if ($check->getAttribute('status') === 'noupdate') {
            return null;
        }
        if ($check->getAttribute('status') !== 'ok') {
            throw new RuntimeException(sprintf('%s 官方更新检查失败', $target));
        }
        $version = $check->getAttribute('version');
        $codebase = $check->getAttribute('codebase');
        $hash = strtolower($check->getAttribute('hash_sha256'));
        if (!validateVersion($version) || !filter_var($codebase, FILTER_VALIDATE_URL) || !in_array(parse_url($codebase, PHP_URL_SCHEME), ['http', 'https'], true) || preg_match('/^[a-f0-9]{64}$/', $hash) !== 1) {
            throw new RuntimeException(sprintf('%s 官方更新元数据无效', $target));
        }
        // Edge 的实际响应不含 size，包大小仍由下载上限和本地校验约束
        $size = null;
        if ($check->hasAttribute('size')) {
            $rawSize = $check->getAttribute('size');
            if (!ctype_digit($rawSize) || (float)$rawSize <= 0 || (float)$rawSize > MAX_PACKAGE_BYTES) {
                throw new RuntimeException(sprintf('%s 官方更新包大小无效', $target));
            }
            $size = (int)$rawSize;
        }
        return ['version' => $version, 'download_url' => $codebase, 'sha256' => $hash, 'size' => $size];
    } finally {
        libxml_clear_errors();
        libxml_use_internal_errors($previous);
    }
}

function downloadOfficialPackage(string $target, string $downloadUrl): string
{
    if (!function_exists('curl_init')) {
        throw new RuntimeException('PHP cURL 扩展未启用');
    }
    if (!in_array($target, ['chrome', 'edge'], true) || !filter_var($downloadUrl, FILTER_VALIDATE_URL) || !in_array(parse_url($downloadUrl, PHP_URL_SCHEME), ['http', 'https'], true)) {
        throw new RuntimeException('官方包下载地址无效');
    }
    $temp = tempnam(sys_get_temp_dir(), 'steam-buff-crx-');
    if ($temp === false) {
        throw new RuntimeException('无法创建下载临时文件');
    }
    $output = fopen($temp, 'wb');
    if ($output === false) {
        removeTemporaryFile($temp);
        throw new RuntimeException('无法打开下载临时文件');
    }
    $bytes = 0;
    $curl = curl_init($downloadUrl);
    if ($curl === false) {
        fclose($output);
        removeTemporaryFile($temp);
        throw new RuntimeException('无法初始化官方包请求');
    }
    curl_setopt_array($curl, [
        CURLOPT_FOLLOWLOCATION => true,
        CURLOPT_MAXREDIRS => 3,
        CURLOPT_PROTOCOLS => CURLPROTO_HTTP | CURLPROTO_HTTPS,
        CURLOPT_REDIR_PROTOCOLS => CURLPROTO_HTTP | CURLPROTO_HTTPS,
        CURLOPT_CONNECTTIMEOUT => 15,
        CURLOPT_TIMEOUT => 120,
        CURLOPT_USERAGENT => REQUEST_USER_AGENT,
        CURLOPT_HTTPHEADER => ['Accept: application/x-chrome-extension, */*'],
        CURLOPT_WRITEFUNCTION => static function ($handle, string $chunk) use (&$bytes, $output): int {
            $length = strlen($chunk);
            if ($bytes + $length > MAX_PACKAGE_BYTES) {
                return 0;
            }
            $written = fwrite($output, $chunk);
            if ($written === false) {
                return 0;
            }
            $bytes += $written;
            return $written;
        },
    ]);
    $result = curl_exec($curl);
    $status = (int)curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
    $curlError = curl_error($curl);
    curl_close($curl);
    fclose($output);
    if ($result === false || $status !== 200) {
        removeTemporaryFile($temp);
        $detail = $curlError !== '' ? '：' . $curlError : '';
        throw new RuntimeException(sprintf('%s 官方包下载失败（HTTP %d）%s', $target, $status, $detail));
    }
    if ($bytes <= 0 || $bytes > MAX_PACKAGE_BYTES) {
        removeTemporaryFile($temp);
        throw new RuntimeException(sprintf('%s 官方包大小无效', $target));
    }
    return $temp;
}

function readLittleEndianUint32(string $bytes, int $offset): int
{
    if (strlen($bytes) < $offset + 4) {
        throw new RuntimeException('CRX 头部长度不足');
    }
    return (int)unpack('Vvalue', substr($bytes, $offset, 4))['value'];
}

function readVarint(string $data, int &$offset): int
{
    $value = 0;
    for ($index = 0; $index < 10; $index++) {
        if ($offset >= strlen($data)) {
            throw new RuntimeException('CRX protobuf 数据不完整');
        }
        $byte = ord($data[$offset++]);
        $value |= ($byte & 0x7f) << ($index * 7);
        if (($byte & 0x80) === 0) {
            return $value;
        }
    }
    throw new RuntimeException('CRX protobuf varint 无效');
}

function protobufFields(string $data): array
{
    $fields = [];
    $offset = 0;
    $length = strlen($data);
    while ($offset < $length) {
        $key = readVarint($data, $offset);
        $number = $key >> 3;
        $wire = $key & 7;
        if ($number < 1) {
            throw new RuntimeException('CRX protobuf 字段无效');
        }
        $bytes = null;
        if ($wire === 0) {
            readVarint($data, $offset);
        } elseif ($wire === 1) {
            $offset += 8;
        } elseif ($wire === 2) {
            $size = readVarint($data, $offset);
            if ($size > $length - $offset) {
                throw new RuntimeException('CRX protobuf 字段长度无效');
            }
            $bytes = substr($data, $offset, $size);
            $offset += $size;
        } elseif ($wire === 5) {
            $offset += 4;
        } else {
            throw new RuntimeException('CRX protobuf wire 类型不支持');
        }
        if ($offset > $length) {
            throw new RuntimeException('CRX protobuf 数据越界');
        }
        $fields[] = ['number' => $number, 'wire' => $wire, 'bytes' => $bytes];
    }
    return $fields;
}

function inspectCrx3(string $path, string $expectedId): array
{
    $file = fopen($path, 'rb');
    if ($file === false) {
        throw new RuntimeException('无法读取 CRX 文件');
    }
    $header = fread($file, 12);
    if ($header === false || strlen($header) !== 12 || substr($header, 0, 4) !== 'Cr24' || readLittleEndianUint32($header, 4) !== 3) {
        fclose($file);
        throw new RuntimeException('官方包不是受支持的 CRX3 文件');
    }
    $headerLength = readLittleEndianUint32($header, 8);
    if ($headerLength <= 0 || $headerLength > MAX_PACKAGE_BYTES - 12) {
        fclose($file);
        throw new RuntimeException('CRX3 头部长度无效');
    }
    $headerData = fread($file, $headerLength);
    $archiveOffset = 12 + $headerLength;
    fclose($file);
    if ($headerData === false || strlen($headerData) !== $headerLength) {
        throw new RuntimeException('CRX3 头部读取失败');
    }
    $expectedId = strtolower($expectedId);
    foreach (protobufFields($headerData) as $field) {
        if (!in_array($field['number'], [2, 3], true) || $field['wire'] !== 2 || !is_string($field['bytes'])) {
            continue;
        }
        foreach (protobufFields($field['bytes']) as $proof) {
            if ($proof['number'] === 1 && $proof['wire'] === 2 && is_string($proof['bytes']) && $proof['bytes'] !== '') {
                $extensionId = extensionIdFromPublicKey($proof['bytes']);
                if ($extensionId === $expectedId) {
                    return ['archive_offset' => $archiveOffset, 'extension_id' => $extensionId];
                }
            }
        }
    }
    throw new RuntimeException('CRX3 缺少与目标一致的公钥');
}

function extensionIdFromPublicKey(string $publicKey): string
{
    $digest = hash('sha256', $publicKey, true);
    $result = '';
    for ($index = 0; $index < 16; $index++) {
        $byte = ord($digest[$index]);
        $result .= chr(ord('a') + (($byte >> 4) & 0x0f));
        $result .= chr(ord('a') + ($byte & 0x0f));
    }
    return $result;
}

function readPackageManifest(string $path, int $archiveOffset): array
{
    if (!class_exists('PharData')) {
        throw new RuntimeException('PHP Phar 扩展未启用');
    }
    $source = fopen($path, 'rb');
    if ($source === false || fseek($source, $archiveOffset) !== 0) {
        if (is_resource($source)) {
            fclose($source);
        }
        throw new RuntimeException('无法读取 CRX ZIP 内容');
    }
    $temporaryZipPath = tempnam(sys_get_temp_dir(), 'steam-buff-zip-');
    if ($temporaryZipPath === false) {
        fclose($source);
        throw new RuntimeException('无法创建 ZIP 临时文件');
    }
    // PharData 通过文件扩展名识别 ZIP，tempnam 返回的临时名没有扩展名
    $zipPath = $temporaryZipPath . '.zip';
    if (!rename($temporaryZipPath, $zipPath)) {
        fclose($source);
        removeTemporaryFile($temporaryZipPath);
        throw new RuntimeException('无法准备 ZIP 临时文件');
    }
    $zip = fopen($zipPath, 'wb');
    if ($zip === false) {
        fclose($source);
        removeTemporaryFile($zipPath);
        throw new RuntimeException('无法写入 ZIP 临时文件');
    }
    $copied = stream_copy_to_stream($source, $zip);
    $closed = fclose($zip);
    fclose($source);
    if ($copied === false || !$closed) {
        removeTemporaryFile($zipPath);
        throw new RuntimeException('无法写入 ZIP 临时文件');
    }
    try {
        $archive = new PharData($zipPath);
        if (!isset($archive['manifest.json'])) {
            throw new RuntimeException('CRX 缺少 manifest.json');
        }
        $content = $archive['manifest.json']->getContent();
        if (strlen($content) > MAX_MANIFEST_BYTES) {
            throw new RuntimeException('manifest.json 超过大小上限');
        }
        $manifest = json_decode($content, true, 32, JSON_THROW_ON_ERROR);
        if (!is_array($manifest) || !is_string($manifest['version'] ?? null) || !is_int($manifest['manifest_version'] ?? null)) {
            throw new RuntimeException('manifest.json 缺少有效版本字段');
        }
        return $manifest;
    } catch (JsonException $error) {
        throw new RuntimeException('manifest.json 格式无效', 0, $error);
    } catch (Throwable $error) {
        if ($error instanceof RuntimeException) {
            throw $error;
        }
        throw new RuntimeException('CRX ZIP 内容无效', 0, $error);
    } finally {
        unset($archive);
        removeTemporaryFile($zipPath);
    }
}

function inspectOfficialPackage(string $target, string $path): array
{
    $size = filesize($path);
    if ($size === false || $size <= 0 || $size > MAX_PACKAGE_BYTES) {
        throw new RuntimeException(sprintf('%s 官方包大小无效', $target));
    }
    $expectedId = $target === 'chrome' ? CHROME_EXTENSION_ID : EDGE_EXTENSION_ID;
    $crx = inspectCrx3($path, $expectedId);
    $manifest = readPackageManifest($path, $crx['archive_offset']);
    $version = $manifest['version'];
    if (!validateVersion($version)) {
        throw new RuntimeException(sprintf('%s 官方包版本无效', $target));
    }
    if (!in_array($manifest['manifest_version'], [2, 3], true)) {
        throw new RuntimeException(sprintf('%s Manifest 版本不受支持', $target));
    }
    $hash = hash_file('sha256', $path);
    if (!is_string($hash)) {
        throw new RuntimeException(sprintf('%s 官方包哈希计算失败', $target));
    }
    return [
        'version' => $version,
        'extension_id' => $expectedId,
        'package_kind' => 'crx',
        'sha256' => $hash,
        'size' => $size,
    ];
}

function validatePackageUpdate(string $target, array $entry, array $update): void
{
    if (comparePackageVersions($entry['version'], $update['version']) !== 0) {
        throw new RuntimeException(sprintf('%s 官方包版本与更新清单不一致', $target));
    }
    if (!hash_equals($update['sha256'], strtolower($entry['sha256']))) {
        throw new RuntimeException(sprintf('%s 官方包哈希与更新清单不一致', $target));
    }
    if ($update['size'] !== null && $entry['size'] !== $update['size']) {
        throw new RuntimeException(sprintf('%s 官方包大小与更新清单不一致', $target));
    }
}

function writeStagingPackage(string $target, string $sourcePath, array $entry): void
{
    ensureStagingDirectory($target);
    $packagePath = stagingPackagePath($target);
    $metaPath = stagingMetaPath($target);
    $part = $packagePath . '.' . bin2hex(random_bytes(8)) . '.part';
    if (!copy($sourcePath, $part) || !rename($part, $packagePath)) {
        removeTemporaryFile($part);
        throw new RuntimeException(sprintf('无法写入 %s 暂存包', $target));
    }
    $meta = [
        'target' => $target,
        'version' => $entry['version'],
        'extension_id' => $entry['extension_id'],
        'package_kind' => $entry['package_kind'],
        'sha256' => $entry['sha256'],
        'size' => $entry['size'],
    ];
    $encoded = json_encode($meta, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
    $metaPart = $metaPath . '.' . bin2hex(random_bytes(8)) . '.part';
    if (file_put_contents($metaPart, $encoded, LOCK_EX) === false || !rename($metaPart, $metaPath)) {
        removeTemporaryFile($metaPart);
        removeTemporaryFile($packagePath);
        throw new RuntimeException(sprintf('无法写入 %s 暂存元数据', $target));
    }
}

function readStagingMeta(string $target): array
{
    $metaPath = stagingMetaPath($target);
    $packagePath = stagingPackagePath($target);
    if (!is_file($metaPath) || !is_file($packagePath)) {
        throw new RuntimeException(sprintf('%s 暂存包不存在', $target));
    }
    $content = file_get_contents($metaPath);
    if ($content === false) {
        throw new RuntimeException(sprintf('%s 暂存元数据不可读', $target));
    }
    try {
        $meta = json_decode($content, true, 16, JSON_THROW_ON_ERROR);
    } catch (JsonException $error) {
        throw new RuntimeException(sprintf('%s 暂存元数据无效', $target), 0, $error);
    }
    if (!is_array($meta) || ($meta['target'] ?? null) !== $target) {
        throw new RuntimeException(sprintf('%s 暂存元数据目标不匹配', $target));
    }
    $version = $meta['version'] ?? null;
    $expectedId = $target === 'chrome' ? CHROME_EXTENSION_ID : EDGE_EXTENSION_ID;
    if (!is_string($version) || !validateVersion($version) || ($meta['extension_id'] ?? null) !== $expectedId || ($meta['package_kind'] ?? null) !== 'crx' || !is_string($meta['sha256'] ?? null) || !is_int($meta['size'] ?? null)) {
        throw new RuntimeException(sprintf('%s 暂存元数据无效', $target));
    }
    $size = filesize($packagePath);
    $hash = hash_file('sha256', $packagePath);
    if ($size === false || $size !== $meta['size'] || !is_string($hash) || !hash_equals(strtolower($meta['sha256']), strtolower($hash))) {
        throw new RuntimeException(sprintf('%s 暂存包校验失败', $target));
    }
    return $meta;
}

function fetchOfficialStagingPackage(string $target, string $currentVersion): array
{
    if (!in_array($target, ['chrome', 'edge'], true)) {
        throw new RuntimeException('不支持的官方包目标');
    }
    if (!validateVersion($currentVersion)) {
        throw new RuntimeException('当前版本无效');
    }
    $update = fetchOfficialUpdateMetadata($target, $currentVersion);
    if ($update === null) {
        return [
            'status' => 'unchanged',
            'target' => $target,
            'version' => $currentVersion,
        ];
    }
    if ($currentVersion !== '0.0.0.0' && comparePackageVersions($update['version'], $currentVersion) < 0) {
        throw new RuntimeException(sprintf('%s 官方版本低于已发布版本，拒绝降级', $target));
    }
    if ($currentVersion !== '0.0.0.0' && comparePackageVersions($update['version'], $currentVersion) === 0) {
        return [
            'status' => 'unchanged',
            'target' => $target,
            'version' => $currentVersion,
        ];
    }
    $download = downloadOfficialPackage($target, $update['download_url']);
    try {
        $entry = inspectOfficialPackage($target, $download);
        validatePackageUpdate($target, $entry, $update);
        writeStagingPackage($target, $download, $entry);
        return [
            'status' => 'updated',
            'target' => $target,
            'version' => $entry['version'],
            'extension_id' => $entry['extension_id'],
            'package_kind' => $entry['package_kind'],
            'sha256' => $entry['sha256'],
            'size' => $entry['size'],
        ];
    } finally {
        removeTemporaryFile($download);
    }
}

function ossConfig(): array
{
    $oss = installerConfig()['oss'] ?? null;
    if (!is_array($oss)) {
        throw new RuntimeException('OSS 配置无效');
    }
    foreach (['endpoint', 'bucket', 'access_key_id', 'access_key_secret', 'public_base_url', 'object_prefix'] as $key) {
        if (!is_string($oss[$key] ?? null) || $oss[$key] === '') {
            throw new RuntimeException(sprintf('OSS 配置缺少 %s', $key));
        }
    }
    return $oss;
}

function ossObjectKey(string $target, string $version, string $prefix): string
{
    return $prefix . $target . '/' . $version . '/extension.crx';
}

function ossPublicUrl(string $publicBaseUrl, string $objectKey): string
{
    return rtrim($publicBaseUrl, '/') . '/' . ltrim($objectKey, '/');
}

function ossPutObjectPublicRead(string $objectKey, string $filePath, string $contentType = 'application/x-chrome-extension'): string
{
    if (!function_exists('curl_init')) {
        throw new RuntimeException('PHP cURL 扩展未启用');
    }
    $oss = ossConfig();
    $size = filesize($filePath);
    if ($size === false || $size <= 0 || $size > MAX_PACKAGE_BYTES) {
        throw new RuntimeException('上传文件大小无效');
    }
    $body = file_get_contents($filePath);
    if ($body === false || strlen($body) !== $size) {
        throw new RuntimeException('无法读取上传文件');
    }
    $endpointHost = parse_url($oss['endpoint'], PHP_URL_HOST);
    $endpointScheme = parse_url($oss['endpoint'], PHP_URL_SCHEME);
    if (!is_string($endpointHost) || $endpointHost === '' || !in_array($endpointScheme, ['http', 'https'], true)) {
        throw new RuntimeException('OSS endpoint 无效');
    }
    $bucket = $oss['bucket'];
    $date = gmdate('D, d M Y H:i:s \G\M\T');
    $acl = 'public-read';
    $canonicalHeaders = 'x-oss-object-acl:' . $acl . "\n";
    $canonicalResource = '/' . $bucket . '/' . ltrim($objectKey, '/');
    $stringToSign = "PUT\n\n" . $contentType . "\n" . $date . "\n" . $canonicalHeaders . $canonicalResource;
    $signature = base64_encode(hash_hmac('sha1', $stringToSign, $oss['access_key_secret'], true));
    $host = $bucket . '.' . $endpointHost;
    $url = $endpointScheme . '://' . $host . '/' . ltrim($objectKey, '/');
    $curl = curl_init($url);
    if ($curl === false) {
        throw new RuntimeException('无法初始化 OSS 上传');
    }
    curl_setopt_array($curl, [
        CURLOPT_CUSTOMREQUEST => 'PUT',
        CURLOPT_POSTFIELDS => $body,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 15,
        CURLOPT_TIMEOUT => 120,
        CURLOPT_HTTPHEADER => [
            'Date: ' . $date,
            'Content-Type: ' . $contentType,
            'Content-Length: ' . (string)$size,
            'x-oss-object-acl: ' . $acl,
            'Authorization: OSS ' . $oss['access_key_id'] . ':' . $signature,
            'Host: ' . $host,
        ],
    ]);
    $response = curl_exec($curl);
    $status = (int)curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
    $curlError = curl_error($curl);
    curl_close($curl);
    if ($response === false || $status < 200 || $status >= 300) {
        $detail = $curlError !== '' ? '：' . $curlError : '';
        throw new RuntimeException(sprintf('OSS 上传失败（HTTP %d）%s', $status, $detail));
    }
    return ossPublicUrl($oss['public_base_url'], $objectKey);
}

function buildSteamEntry(array $chrome): array
{
    return [
        'version' => $chrome['version'],
        'extension_id' => $chrome['extension_id'],
        'package_kind' => 'crx',
        'package_target' => 'chrome',
    ];
}
