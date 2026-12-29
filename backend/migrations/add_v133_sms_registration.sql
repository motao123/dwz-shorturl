-- migrate: after add_v132_bio_collab.sql
--
-- v1.33 短信验证码注册：
--   1) members 增加 phone / phone_verified（手机号注册账号）；
--   2) system_configs 写入「短信服务」与「注册方式」配置（INSERT IGNORE，不覆盖已修改值）。
-- 全部列/索引按「不存在才创建」实现，重复执行安全。
SET @schema = DATABASE();

-- --- members.phone ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'phone');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN phone VARCHAR(20) NOT NULL DEFAULT '''' COMMENT ''normalised mobile phone (SMS registration)''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- members.phone_verified ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'phone_verified');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN phone_verified TINYINT NOT NULL DEFAULT 0 COMMENT ''1 = phone verified by SMS code''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- members.idx_members_phone ---
SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND INDEX_NAME = 'idx_members_phone');
SET @sql = IF(@i = 0,
  'ALTER TABLE members ADD INDEX idx_members_phone (phone)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- system_configs: 短信服务（0654 短信通道 3） ---
INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('sms.enabled',       'false', 'bool',   '短信服务总开关：关闭后无法发送短信验证码，也不能使用手机号注册', 0),
('sms.api_url',       'https://ffsms.0654.cn/api/v1/send', 'string', '短信发送接口地址（0654 短信通道3；HTTPS 不可用时改为 http://120.26.69.132:7891/api/v1/send）', 0),
('sms.account',       '',      'string', '短信接口账号（由短信服务商提供）', 0),
('sms.password',      '',      'string', '短信接口密码（32 位 MD5 值；填写明文将自动按 MD5 发送；保存后仅显示掩码）', 0),
('sms.sign',          '',      'string', '短信签名（如 短网址；发送时自动加【】前缀）', 0),
('sms.template',      '您的验证码为 {code}，{minutes} 分钟内有效，请勿泄露给他人。', 'string', '验证码短信内容模板，支持 {code} 与 {minutes} 占位符', 0),
('sms.code_ttl',      '300',   'int',    '验证码有效期（秒，60-3600）', 0),
('sms.send_interval', '60',    'int',    '同一手机号两次发送的最小间隔（秒，10-3600）', 0),
('sms.daily_limit',   '10',    'int',    '同一手机号每日最多发送条数（1-100）', 0);

-- --- system_configs: 会员注册方式 ---
INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('member.registration_enabled', 'true',  'bool',   '开放前台注册：关闭后会员登录页不再提供注册入口，也不接受新注册', 0),
('member.registration_mode',    'email', 'string', '注册方式：email=仅邮箱注册；both=邮箱或手机号（短信验证码）均可；phone=强制手机号注册（必须短信验证码）', 0);
