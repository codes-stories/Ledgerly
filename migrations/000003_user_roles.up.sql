ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'owner' CHECK (role IN ('owner','ops'));

INSERT INTO users(email,password_hash,full_name,role)
VALUES (
  'ops@ledgerly.test',
  '$2a$10$.baybAsYQxpNwYvYpS7HOeK7mL5JQkXdyfGdZV1JM/4sXabW8kcBa',
  'Ledgerly Operations Reviewer',
  'ops'
);
