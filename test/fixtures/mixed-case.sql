--
-- PostgreSQL database dump
--

\restrict SXsW3Ucryn9xeeqvevHdwDxhSf4O6ORG2EMGNwgZuTGKNBHDxJuf8dxYRmBSuzh

-- Dumped from database version 14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)
-- Dumped by pg_dump version 14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'SQL_ASCII';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: MixedCaseOrders; Type: TABLE; Schema: public; Owner: postgres
--

CREATE TABLE public."MixedCaseOrders" (
    id integer NOT NULL,
    note text
);


ALTER TABLE public."MixedCaseOrders" OWNER TO postgres;

--
-- Name: customers; Type: TABLE; Schema: public; Owner: postgres
--

CREATE TABLE public.customers (
    id integer NOT NULL,
    name text
);


ALTER TABLE public.customers OWNER TO postgres;

--
-- Data for Name: MixedCaseOrders; Type: TABLE DATA; Schema: public; Owner: postgres
--

COPY public."MixedCaseOrders" (id, note) FROM stdin;
1	c4ca4238a0b923820dcc509a6f75849b
2	c81e728d9d4c2f636f067f89cc14862c
3	eccbc87e4b5ce2fe28308fd9f2a7baf3
4	a87ff679a2f3e71d9181a67b7542122c
5	e4da3b7fbbce2345d7772b0674a318d5
6	1679091c5a880faf6fb5e6087eb1b2dc
7	8f14e45fceea167a5a36dedd4bea2543
\.


--
-- Data for Name: customers; Type: TABLE DATA; Schema: public; Owner: postgres
--

COPY public.customers (id, name) FROM stdin;
1	c4ca4238a0b923820dcc509a6f75849b
2	c81e728d9d4c2f636f067f89cc14862c
3	eccbc87e4b5ce2fe28308fd9f2a7baf3
4	a87ff679a2f3e71d9181a67b7542122c
5	e4da3b7fbbce2345d7772b0674a318d5
\.


--
-- Name: MixedCaseOrders MixedCaseOrders_pkey; Type: CONSTRAINT; Schema: public; Owner: postgres
--

ALTER TABLE ONLY public."MixedCaseOrders"
    ADD CONSTRAINT "MixedCaseOrders_pkey" PRIMARY KEY (id);


--
-- Name: customers customers_pkey; Type: CONSTRAINT; Schema: public; Owner: postgres
--

ALTER TABLE ONLY public.customers
    ADD CONSTRAINT customers_pkey PRIMARY KEY (id);


--
-- PostgreSQL database dump complete
--

\unrestrict SXsW3Ucryn9xeeqvevHdwDxhSf4O6ORG2EMGNwgZuTGKNBHDxJuf8dxYRmBSuzh

