<?php
declare(strict_types=1);

/*
 * Steam Buff 扩展安装器 Edge 包拉取
 *
 * 可 HTTP 直调或被 sync.php include；有更新时写入 data/tmp/edge/
 */

require_once __DIR__ . DIRECTORY_SEPARATOR . 'config.php';

if (!function_exists('fetch_edge_package')) {
    function fetch_edge_package(string $currentVersion): array
    {
        return fetchOfficialStagingPackage('edge', $currentVersion);
    }
}

if (isDirectHttpScript(__FILE__)) {
    sendSecurityHeaders();
    $method = strtoupper((string)($_SERVER['REQUEST_METHOD'] ?? ''));
    if (!in_array($method, ['GET', 'POST'], true)) {
        header('Allow: GET, POST');
        respondError(405, 'fetch-edge 必须使用 GET 或 POST');
    }
    try {
        $currentVersion = (string)($_GET['current_version'] ?? $_POST['current_version'] ?? '0.0.0.0');
        $result = withStagingLock(static fn (): array => fetch_edge_package($currentVersion));
        respondJson($result);
    } catch (StagingBusy $error) {
        respondError(409, $error->getMessage());
    } catch (Throwable $error) {
        error_log('[steam-buff] fetch-edge failed: ' . $error->getMessage());
        respondError(502, 'Edge 包拉取失败');
    }
}
