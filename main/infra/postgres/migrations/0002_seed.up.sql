-- ============================================================
-- USERS
-- ============================================================

INSERT INTO users (name, role) VALUES
    ('olga.ow', 'owner'),

    ('oleg.ow', 'owner'),

    ('ivan.cl', 'client'),

    ('maria.cl', 'client'),

    ('petr.ctl', 'controller'),

    ('ann.ctl', 'controller')

ON CONFLICT (id) DO NOTHING;




