-- Migration 108 down: intentionally non-destructive.
-- Migration 108 is an additive reconciliation guard for Backup & Historical Explorer
-- tables (097-103, 107). Rolling back version 108 must NEVER drop tables or delete data.
SELECT 1;
