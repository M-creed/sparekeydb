--
-- PostgreSQL database dump
--

\restrict 6hsbqLbvl9m9kEDTRE3uDYwM2ziIXsuV2uRuPs3HrkEi3zjaE3oDQBLAgHAJ7qi

-- Dumped from database version 14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)
-- Dumped by pg_dump version 14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: app_data; Type: TABLE; Schema: public; Owner: app_owner
--

CREATE TABLE public.app_data (
    id integer NOT NULL,
    note text NOT NULL
);


ALTER TABLE public.app_data OWNER TO app_owner;

--
-- Name: app_data_id_seq; Type: SEQUENCE; Schema: public; Owner: app_owner
--

CREATE SEQUENCE public.app_data_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


ALTER TABLE public.app_data_id_seq OWNER TO app_owner;

--
-- Name: app_data_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: app_owner
--

ALTER SEQUENCE public.app_data_id_seq OWNED BY public.app_data.id;


--
-- Name: app_data id; Type: DEFAULT; Schema: public; Owner: app_owner
--

ALTER TABLE ONLY public.app_data ALTER COLUMN id SET DEFAULT nextval('public.app_data_id_seq'::regclass);


--
-- Data for Name: app_data; Type: TABLE DATA; Schema: public; Owner: app_owner
--

COPY public.app_data (id, note) FROM stdin;
1	a
2	b
3	c
\.


--
-- Name: app_data_id_seq; Type: SEQUENCE SET; Schema: public; Owner: app_owner
--

SELECT pg_catalog.setval('public.app_data_id_seq', 3, true);


--
-- Name: app_data app_data_pkey; Type: CONSTRAINT; Schema: public; Owner: app_owner
--

ALTER TABLE ONLY public.app_data
    ADD CONSTRAINT app_data_pkey PRIMARY KEY (id);


--
-- PostgreSQL database dump complete
--

\unrestrict 6hsbqLbvl9m9kEDTRE3uDYwM2ziIXsuV2uRuPs3HrkEi3zjaE3oDQBLAgHAJ7qi

