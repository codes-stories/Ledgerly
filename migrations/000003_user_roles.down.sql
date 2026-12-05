DELETE FROM users WHERE email='ops@ledgerly.test' AND role='ops';
ALTER TABLE users DROP COLUMN role;
