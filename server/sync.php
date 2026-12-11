<?php
declare(strict_types=1);

/*
 * Steam Buff 扩展安装器同步编排
 *
 * 计划任务 HTTP 入口：拉取 Chrome/Edge → 上传 OSS → 只写 manifest，并回读 installer.json
 */

require_once __DIR__ . DIRECTORY_SEPARATOR . 'config.php';
require_once __DIR__ . DIRECTORY_SEPARATOR . 'fetch-chrome.php';
require_once __DIR__ . DIRECTORY_SEPARATOR . 'fetch-edge.php';
require_once __DIR__ . DIRECTORY_SEPARATOR . 'upload-oss.php';

if (!function_exists('syncOfficialPackages')) {
    /**
     * 同步官方包：锁 → fetch chrome/edge → 有更新则 OSS 上传 → 原子写清单
     *
     * @return array{changed:bool,manifest:array,versions:array{chrome:string,edge:string},installer:array{version:string,download:string}}
     */
    function syncOfficialPackages(): array
    {
        return withStagingLock(static function (): array {
            try {
                $result = prepareOfficialRelease();
            } catch (Throwable $error) {
                try {
                    cleanStaging();
                } catch (Throwable $cleanupError) {
                    throw new RuntimeException($error->getMessage() . '；' . $cleanupError->getMessage(), 0, $error);
                }
                throw $error;
            }
            cleanStaging();
            if ($result['changed']) {
                writeManifestAtomically($result['manifest']);
            }
            return $result;
        });
    }

    // 取包和上传完成后才提交清单，错误时上一份清单仍可用
    function prepareOfficialRelease(): array
    {
        $installer = readStoredInstallerRelease();
        if ($installer === null) {
            throw new RuntimeException('安装器版本信息尚未部署');
        }
        $stored = readStoredManifest();
        $entries = [];
        $changed = false;

        foreach (['chrome', 'edge'] as $target) {
            $previous = $stored['latest'][$target] ?? null;
            if ($previous !== null) {
                validatePackageEntry($target, $previous);
            }
            $currentVersion = is_array($previous) ? (string)$previous['version'] : '0.0.0.0';
            $fetch = $target === 'chrome'
                ? fetch_chrome_package($currentVersion)
                : fetch_edge_package($currentVersion);

            if (($fetch['status'] ?? null) === 'unchanged') {
                if ($previous === null) {
                    throw new RuntimeException(sprintf('%s 本地无清单且官方未返回可用版本', $target));
                }
                $entries[$target] = $previous;
                continue;
            }
            if (($fetch['status'] ?? null) !== 'updated') {
                throw new RuntimeException(sprintf('%s 拉取结果无效', $target));
            }
            if ($previous !== null && comparePackageVersions((string)$fetch['version'], (string)$previous['version']) < 0) {
                throw new RuntimeException(sprintf('%s 官方版本低于已发布版本，拒绝降级', $target));
            }

            $upload = upload_oss_target($target);
            foreach (['target', 'version', 'extension_id', 'package_kind', 'sha256', 'size'] as $field) {
                if (!array_key_exists($field, $fetch) || !array_key_exists($field, $upload) || $fetch[$field] !== $upload[$field]) {
                    throw new RuntimeException(sprintf('%s 取包与上传的 %s 不一致', $target, $field));
                }
            }
            $url = $upload['url'] ?? null;
            if (!validateHttpsDownloadUrl($url)) {
                throw new RuntimeException(sprintf('%s OSS 返回地址无效', $target));
            }
            $entries[$target] = [
                'version' => $fetch['version'],
                'extension_id' => $fetch['extension_id'],
                'package_kind' => 'crx',
                'sha256' => $fetch['sha256'],
                'size' => $fetch['size'],
                'download' => $url,
            ];
            validatePackageEntry($target, $entries[$target]);
            $changed = true;
        }

        $chrome = $entries['chrome'];
        $steam = buildSteamEntry($chrome);
        if (
            is_array($stored)
            && !$changed
            && ($stored['latest']['steam']['version'] ?? null) === $steam['version']
            && ($stored['latest']['steam']['extension_id'] ?? null) === $steam['extension_id']
            && ($stored['latest']['steam']['package_kind'] ?? null) === 'crx'
            && ($stored['latest']['steam']['package_target'] ?? null) === 'chrome'
        ) {
            return [
                'changed' => false,
                'manifest' => $stored,
                'versions' => [
                    'chrome' => $entries['chrome']['version'],
                    'edge' => $entries['edge']['version'],
                ],
                'installer' => $installer,
            ];
        }

        $manifest = [
            'schema_version' => SCHEMA_VERSION,
            'published_at' => gmdate('c'),
            'latest' => [
                'chrome' => $chrome,
                'edge' => $entries['edge'],
                'steam' => $steam,
            ],
        ];
        return [
            'changed' => true,
            'manifest' => $manifest,
            'versions' => [
                'chrome' => $chrome['version'],
                'edge' => $entries['edge']['version'],
            ],
            'installer' => $installer,
        ];
    }
}

if (isDirectHttpScript(__FILE__)) {
    sendSecurityHeaders();
    $method = strtoupper((string)($_SERVER['REQUEST_METHOD'] ?? ''));
    if (!in_array($method, ['GET', 'POST'], true)) {
        header('Allow: GET, POST');
        respondError(405, 'sync 必须使用 GET 或 POST');
    }
    try {
        error_log('[steam-buff] official package sync started');
        appendSyncLog('official package sync started');
        $result = syncOfficialPackages();
        $status = $result['changed'] ? 'updated' : 'unchanged';
        $versionSummary = sprintf(
            'chrome=%s edge=%s installer=%s',
            $result['versions']['chrome'],
            $result['versions']['edge'],
            $result['installer']['version']
        );
        error_log('[steam-buff] official package sync ' . $status);
        appendSyncLog('official package sync ' . $status . ' ' . $versionSummary);
        if ($method === 'POST') {
            respondJson($result['manifest']);
        }
        respondJson([
            'status' => $result['changed'] ? 'updated' : 'unchanged',
            'message' => $result['changed'] ? '已同步新版本' : '版本未变化，无需同步',
            'versions' => $result['versions'],
            'manifest' => $result['manifest'],
            'installer' => $result['installer'],
        ]);
    } catch (StagingBusy $error) {
        respondError(409, $error->getMessage());
    } catch (Throwable $error) {
        $failure = sprintf('official package sync failed: %s: %s', get_class($error), $error->getMessage());
        error_log('[steam-buff] ' . $failure);
        appendSyncLog($failure);
        respondError(502, '官方包同步失败');
    }
}
