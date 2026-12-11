<?php
declare(strict_types=1);

/*
 * Steam Buff 扩展安装器 OSS 上传
 *
 * 将 data/tmp/{target}/ 暂存包以 public-read 上传到阿里云 OSS，返回 HTTPS URL
 */

require_once __DIR__ . DIRECTORY_SEPARATOR . 'config.php';

if (!function_exists('upload_oss_target')) {
    /**
     * 上传指定目标的暂存包到 OSS
     *
     * @return array{status:string,target:string,version:string,object_key:string,url:string,sha256:string,size:int}
     */
    function upload_oss_target(string $target): array
    {
        if (!in_array($target, ['chrome', 'edge'], true)) {
            throw new RuntimeException('target 必须是 chrome 或 edge');
        }
        $meta = readStagingMeta($target);
        $oss = ossConfig();
        $objectKey = ossObjectKey($target, (string)$meta['version'], $oss['object_prefix']);
        $url = ossPutObjectPublicRead($objectKey, stagingPackagePath($target));
        if (!validateHttpsDownloadUrl($url)) {
            throw new RuntimeException('OSS 公开地址必须是 HTTPS');
        }
        return [
            'status' => 'uploaded',
            'target' => $target,
            'version' => $meta['version'],
            'extension_id' => $meta['extension_id'],
            'package_kind' => $meta['package_kind'],
            'sha256' => $meta['sha256'],
            'size' => $meta['size'],
            'object_key' => $objectKey,
            'url' => $url,
        ];
    }
}

if (isDirectHttpScript(__FILE__)) {
    sendSecurityHeaders();
    $method = strtoupper((string)($_SERVER['REQUEST_METHOD'] ?? ''));
    if (!in_array($method, ['GET', 'POST'], true)) {
        header('Allow: GET, POST');
        respondError(405, 'upload-oss 必须使用 GET 或 POST');
    }
    try {
        $target = (string)($_GET['target'] ?? $_POST['target'] ?? '');
        $result = withStagingLock(static fn (): array => upload_oss_target($target));
        respondJson($result);
    } catch (StagingBusy $error) {
        respondError(409, $error->getMessage());
    } catch (Throwable $error) {
        error_log('[steam-buff] upload-oss failed: ' . $error->getMessage());
        respondError(502, 'OSS 上传失败');
    }
}
