<?php
declare(strict_types=1);

/*
 * Steam Buff 扩展安装器主 API
 *
 * GET 返回已发布 manifest.json 或 installer.json；不提供下载或同步
 */

require_once __DIR__ . DIRECTORY_SEPARATOR . 'config.php';

sendSecurityHeaders();

$method = strtoupper((string)($_SERVER['REQUEST_METHOD'] ?? ''));
if ($method !== 'GET') {
    header('Allow: GET');
    respondError(405, 'api 必须使用 GET');
}

$action = (string)($_GET['action'] ?? '');
if ($action === 'installer') {
    respondJson(readInstallerRelease());
}
if ($action !== '' && $action !== 'manifest') {
    respondError(400, 'action 必须为空、manifest 或 installer');
}

respondJson(readManifest());
