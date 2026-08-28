DROP INDEX IF EXISTS idx_rca_reports_user_rating;
ALTER TABLE rca_reports 
    DROP COLUMN IF EXISTS rated_at,
    DROP COLUMN IF EXISTS user_feedback,
    DROP COLUMN IF EXISTS user_rating;
