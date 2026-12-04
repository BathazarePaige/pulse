-- +goose Up
-- Staff find an organization by its name, its slug, its ID or its owner's
-- address, across every tenant. It's the one way past the row policy for
-- them, so it reads a few columns and returns a page, and nothing else.
GRANT SELECT (id, name, slug, state) ON organizations TO identity_pruner;
GRANT SELECT (tenant_id, user_id, role) ON members TO identity_pruner;
GRANT SELECT (id, email) ON users TO identity_pruner;

-- +goose StatementBegin
CREATE FUNCTION find_organizations(q text, n int)
RETURNS TABLE (id uuid, name text, slug text, state text, owner text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
    SELECT o.id, o.name, o.slug, o.state, min(u.email)
    FROM organizations o
    LEFT JOIN members m ON m.tenant_id = o.id AND m.role = 'owner'
    LEFT JOIN users u ON u.id = m.user_id
    WHERE o.id::text = q OR o.slug = lower(q) OR strpos(lower(o.name), lower(q)) > 0
       OR lower(u.email) = lower(q)
    GROUP BY o.id
    ORDER BY o.name
    LIMIT least(n, 50)
$$;
-- +goose StatementEnd

GRANT CREATE ON SCHEMA public TO identity_pruner;
ALTER FUNCTION find_organizations OWNER TO identity_pruner;
REVOKE CREATE ON SCHEMA public FROM identity_pruner;
REVOKE ALL ON FUNCTION find_organizations FROM PUBLIC;
GRANT EXECUTE ON FUNCTION find_organizations TO identity_app;

-- +goose Down
DROP FUNCTION find_organizations;
REVOKE SELECT (id, email) ON users FROM identity_pruner;
REVOKE SELECT (tenant_id, user_id, role) ON members FROM identity_pruner;
REVOKE SELECT (id, name, slug, state) ON organizations FROM identity_pruner;
