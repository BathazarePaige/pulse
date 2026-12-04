-- Pulse's own staff, as admin knows them: one role each. The addresses are
-- the ones Pulse's identity provider vouches for, and nobody has a password.
INSERT INTO staff (email, name, role) VALUES
    ('theo@pulse.test', 'Theo Brandt', 'support'),
    ('bea@pulse.test', 'Bea Okafor', 'billing'),
    ('sam@pulse.test', 'Sam Rivera', 'engineer'),
    ('lin@pulse.test', 'Lin Zhou', 'lead');
