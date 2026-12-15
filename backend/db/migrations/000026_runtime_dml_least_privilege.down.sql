-- Keep the least-privilege ACLs when rolling back this security migration.
-- Reinstating broad runtime DELETE/UPDATE privileges would re-open the risk.
SELECT 1;
