--
-- PostgreSQL database dump
--

-- A dump from a server that had an extension this target does not. The name is
-- deliberately one no PostgreSQL distribution ships: a real extension such as
-- postgis can be installed on the machine running the test, which would make the
-- case pass and the test prove nothing. pg_dump writes CREATE EXTENSION for an
-- extension it finds on the source, and this is that line.
CREATE EXTENSION IF NOT EXISTS sparekeydb_no_such_extension;

SET statement_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;

CREATE TABLE public.contacts (
    id integer NOT NULL,
    email text
);

ALTER TABLE public.contacts OWNER TO postgres;

COPY public.contacts (id, email) FROM stdin;
1	a@example.com
2	b@example.com
\.
