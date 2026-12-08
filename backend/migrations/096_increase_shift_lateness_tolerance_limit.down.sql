-- 096_increase_shift_lateness_tolerance_limit.down.sql
-- Restores the previous 0..180 CHECK constraint on security_shift_configs.lateness_tolerance_minutes.
-- WARNING: Will fail if any existing shift currently has lateness_tolerance_minutes > 180.

ALTER TABLE security_shift_configs
    DROP CONSTRAINT IF EXISTS security_shift_configs_lateness_tolerance_minutes_check;

ALTER TABLE security_shift_configs
    ADD CONSTRAINT security_shift_configs_lateness_tolerance_minutes_check
    CHECK (lateness_tolerance_minutes >= 0 AND lateness_tolerance_minutes <= 180);
