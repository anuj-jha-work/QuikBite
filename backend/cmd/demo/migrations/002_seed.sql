INSERT INTO inventory (id, available, reserved, consumed)
VALUES (1, 10, 0, 0)
ON CONFLICT (id) DO NOTHING;
