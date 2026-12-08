-- 096_increase_shift_lateness_tolerance_limit.up.sql
-- Increases the maximum allowed lateness_tolerance_minutes on security_shift_configs
-- from 180 minutes to 240 minutes (4 hours). Does not modify existing shift values.

ALTER TABLE security_shift_configs
    DROP CONSTRAINT IF EXISTS security_shift_configs_lateness_tolerance_minutes_check;

ALTER TABLE security_shift_configs
    ADD CONSTRAINT security_shift_configs_lateness_tolerance_minutes_check
    CHECK (lateness_tolerance_minutes >= 0 AND lateness_tolerance_minutes <= 240);
