-- migrate: after add_p2_enhancements.sql
-- F1: guest link claim tokens.
--
-- Anonymous links created through the PHP frontend get a one-time claim token;
-- only its SHA-256 hash is stored here. Member claim requires the plaintext
-- token, so knowing the public uid alone can no longer take over a link.
-- Idempotent via information_schema.

SET @schema = DATABASE();
SET @tbl_exists = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls');
SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'claim_token_hash'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE short_urls ADD COLUMN claim_token_hash VARCHAR(64) NULL COMMENT ''SHA-256 of guest claim token; cleared after claim'' AFTER api_key_id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
