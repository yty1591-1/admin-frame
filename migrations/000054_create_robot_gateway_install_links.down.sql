-- 000054 (down): 移除安装链接表；指纹列恢复 NOT NULL（需无 NULL 行）。

DROP TABLE IF EXISTS robot_gateway_install_link;

-- 回滚前须确保无未绑证设备，否则 MODIFY NOT NULL 会失败。
UPDATE robot_gateway_device
SET certificate_fingerprint = REPEAT('0', 64)
WHERE certificate_fingerprint IS NULL OR certificate_fingerprint = '';

ALTER TABLE robot_gateway_device
    MODIFY COLUMN certificate_fingerprint CHAR(64) NOT NULL
        COMMENT '设备证书 DER 编码 SHA-256 小写十六进制摘要';
