-- Runs once, beside init.sql, when ClickHouse starts on an empty data folder.
-- A server that's running gets it once, by hand.
--
-- analytics keeps its tables in a database of its own, which pulse owns and
-- migrates. The running service may read and add rows there, and nothing
-- else: not metering's.
CREATE DATABASE analytics;
CREATE USER analytics IDENTIFIED BY 'analytics';
GRANT SELECT, INSERT ON analytics.* TO analytics;
