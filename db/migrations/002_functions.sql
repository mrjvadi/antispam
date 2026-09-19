-- ── updated_at auto-update trigger ───────────────────────────────────────────
CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER users_updated_at  BEFORE UPDATE ON users  FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER groups_updated_at BEFORE UPDATE ON groups FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ── Blacklist expiry cleanup (run via pg_cron or cron job) ───────────────────
CREATE OR REPLACE FUNCTION expire_blacklist()
RETURNS void AS $$
BEGIN
    UPDATE blacklist
    SET    is_active = false
    WHERE  is_active = true
      AND  expires_at IS NOT NULL
      AND  expires_at < NOW();
END;
$$ LANGUAGE plpgsql;

-- ── Helper: check if user is admin in group ───────────────────────────────────
CREATE OR REPLACE FUNCTION is_admin(p_group_id BIGINT, p_user_id BIGINT, p_permission INT DEFAULT 1)
RETURNS BOOLEAN AS $$
    SELECT EXISTS (
        SELECT 1 FROM admin_permissions
        WHERE  group_id    = p_group_id
          AND  user_id     = p_user_id
          AND  (permissions & p_permission) = p_permission
    );
$$ LANGUAGE sql STABLE;

-- ── Helper: count active warns for user in group ──────────────────────────────
CREATE OR REPLACE FUNCTION warn_count(p_group_id BIGINT, p_user_id BIGINT)
RETURNS BIGINT AS $$
    SELECT COUNT(*) FROM warns
    WHERE  group_id = p_group_id
      AND  user_id  = p_user_id
      AND  created_at > NOW() - INTERVAL '30 days';
$$ LANGUAGE sql STABLE;
