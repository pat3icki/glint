-- Revert the initial PostgreSQL schema migration.
DROP SCHEMA IF EXISTS blockchain CASCADE;
DROP TABLE IF EXISTS public.issuers;
