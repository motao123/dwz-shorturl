-- migrate: after add_v133_sms_registration.sql
--
-- v1.34 短信上线安全加固：
--   1) members.phone 唯一约束：新增 STORED 生成列 phone_unique = NULLIF(phone, '')，
--      并建立唯一索引。空字符串在生成列中变为 NULL，不参与唯一冲突，
--      因此历史邮箱账号（phone=''）互不冲突；MySQL 8 / MariaDB 通用。
--   2) system_configs 新增 sms.global_daily_limit（全站每日短信预算，默认 500，0=不限制）。
--   3) 更新 sms.api_url 描述：仅允许 HTTPS（本地测试 localhost / 回环地址除外），
--      移除旧的 HTTP IP 回退文案。
-- 所有步骤均按「不存在才创建 / 幂等写入」实现，重复执行安全。
--
-- 升级前检查：若 members 中已存在重复的非空手机号，下方唯一索引会创建失败。
-- 迁移不会自动删除或改写账号数据；请先人工合并/清理重复号码后重跑：
--   SELECT phone, COUNT(*) AS c FROM members WHERE phone <> '' GROUP BY phone HAVING c > 1;
SET @schema = DATABASE();

-- --- members.phone_unique（STORED generated column；空串 -> NULL，不冲突） ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'phone_unique');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN phone_unique VARCHAR(20) GENERATED ALWAYS AS (NULLIF(phone, '''')) STORED COMMENT ''non-empty phone for unique index (v1.34)'' AFTER phone',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- members: unique index on phone_unique ---
SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND INDEX_NAME = 'uniq_members_phone_unique');
SET @sql = IF(@i = 0,
  'ALTER TABLE members ADD UNIQUE INDEX uniq_members_phone_unique (phone_unique)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- system_configs: 全站每日短信预算（v1.34） ---
INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('sms.global_daily_limit', '500', 'int', '全站每日短信发送总条数上限（0-100000，0 表示不限制，默认 500）', 0);

-- --- system_configs: sms.api_url 描述改为仅 HTTPS（不再建议 HTTP IP 回退） ---
UPDATE `system_configs`
SET `description` = '短信发送接口地址（必须使用 HTTPS；仅 localhost / 回环地址允许 HTTP 用于本地测试；0654 短信通道3）'
WHERE `config_key` = 'sms.api_url';
