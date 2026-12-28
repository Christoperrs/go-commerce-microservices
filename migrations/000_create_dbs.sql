-- Create additional service databases on first PostgreSQL startup.
-- (orders_db is created automatically via POSTGRES_DB env var)
CREATE DATABASE catalog_db;
