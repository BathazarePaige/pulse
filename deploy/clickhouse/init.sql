-- Runs once, when ClickHouse starts on an empty data folder. Compose makes the
-- user pulse, which owns the tables and runs the migrations. metering is the
-- running service: it may read and add rows, and nothing else.
CREATE USER metering IDENTIFIED BY 'metering';
GRANT SELECT, INSERT ON pulse.* TO metering;
