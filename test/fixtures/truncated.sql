--
-- PostgreSQL database dump
--

\restrict m5oxuIqzNZwzMEQGRwrhyZVRnRk0OopdxLzupvUQ2PHuvynXd3V5hp2qmUVBrO6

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

--
-- Name: reporting; Type: SCHEMA; Schema: -; Owner: postgres
--

CREATE SCHEMA reporting;


ALTER SCHEMA reporting OWNER TO postgres;

--
-- Name: pgcrypto; Type: EXTENSION; Schema: -; Owner: -
--

CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;


--
-- Name: EXTENSION pgcrypto; Type: COMMENT; Schema: -; Owner: 
--

COMMENT ON EXTENSION pgcrypto IS 'cryptographic functions';


SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: audit; Type: TABLE; Schema: public; Owner: postgres
--

CREATE TABLE public.audit (
    id integer NOT NULL,
    payload jsonb NOT NULL,
    digest bytea
);


ALTER TABLE public.audit OWNER TO postgres;

--
-- Name: audit_id_seq; Type: SEQUENCE; Schema: public; Owner: postgres
--

CREATE SEQUENCE public.audit_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


ALTER TABLE public.audit_id_seq OWNER TO postgres;

--
-- Name: audit_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: postgres
--

ALTER SEQUENCE public.audit_id_seq OWNED BY public.audit.id;


--
-- Name: order_items; Type: TABLE; Schema: public; Owner: postgres
--

CREATE TABLE public.order_items (
    order_id integer NOT NULL,
    sku text NOT NULL,
    qty integer NOT NULL
);


ALTER TABLE public.order_items OWNER TO postgres;

--
-- Name: orders; Type: TABLE; Schema: public; Owner: postgres
--

CREATE TABLE public.orders (
    id bigint NOT NULL,
    user_id integer NOT NULL,
    total numeric(10,2) NOT NULL,
    note text
);


ALTER TABLE public.orders OWNER TO postgres;

--
-- Name: orders_id_seq; Type: SEQUENCE; Schema: public; Owner: postgres
--

CREATE SEQUENCE public.orders_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


ALTER TABLE public.orders_id_seq OWNER TO postgres;

--
-- Name: orders_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: postgres
--

ALTER SEQUENCE public.orders_id_seq OWNED BY public.orders.id;


--
-- Name: users; Type: TABLE; Schema: public; Owner: postgres
--

CREATE TABLE public.users (
    id integer NOT NULL,
    email text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);


ALTER TABLE public.users OWNER TO postgres;

--
-- Name: users_id_seq; Type: SEQUENCE; Schema: public; Owner: postgres
--

CREATE SEQUENCE public.users_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


ALTER TABLE public.users_id_seq OWNER TO postgres;

--
-- Name: users_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: postgres
--

ALTER SEQUENCE public.users_id_seq OWNED BY public.users.id;


--
-- Name: daily_totals; Type: TABLE; Schema: reporting; Owner: postgres
--

CREATE TABLE reporting.daily_totals (
    day date NOT NULL,
    amount numeric(14,2) NOT NULL
);


ALTER TABLE reporting.daily_totals OWNER TO postgres;

--
-- Name: audit id; Type: DEFAULT; Schema: public; Owner: postgres
--

ALTER TABLE ONLY public.audit ALTER COLUMN id SET DEFAULT nextval('public.audit_id_seq'::regclass);


--
-- Name: orders id; Type: DEFAULT; Schema: public; Owner: postgres
--

ALTER TABLE ONLY public.orders ALTER COLUMN id SET DEFAULT nextval('public.orders_id_seq'::regclass);


--
-- Name: users id; Type: DEFAULT; Schema: public; Owner: postgres
--

ALTER TABLE ONLY public.users ALTER COLUMN id SET DEFAULT nextval('public.users_id_seq'::regclass);


--
-- Data for Name: audit; Type: TABLE DATA; Schema: public; Owner: postgres
--

COPY public.audit (id, payload, digest) FROM stdin;
1	{"n": 1, "kind": "login"}	\\x33b8a4c2584fc9f1b6dbf8da314e807cbc29efeb5b73376d1d4196f9cb25dffe
1	{"n": 1, "kind": "login"}	\\x33b8a4c2584fc9f1b6dbf8da314e807cbc29efeb5b73376d1d4196f9cb25dffe
2	{"n": 2, "kind": "login"}	\\x83f5ad7834a9f5c5fb86daa9d68e9bcd0f457148d19a7a958d608a28c4c214f0
2	{"n": 2, "kind": "login"}	\\x83f5ad7834a9f5c5fb86daa9d68e9bcd0f457148d19a7a958d608a28c4c214f0
3	{"n": 3, "kind": "login"}	\\xd817ee70a2663231731f15af5567bd5439d5555c2037905ce1e3f877635d46c0
3	{"n": 3, "kind": "login"}	\\xd817ee70a2663231731f15af5567bd5439d5555c2037905ce1e3f877635d46c0
4	{"n": 4, "kind": "login"}	\\xd524a84795587adfc1dc9ded31064921a90fb70f7bd7bde9ab5d4b4e10e0d123
4	{"n": 4, "kind": "login"}	\\xd524a84795587adfc1dc9ded31064921a90fb70f7bd7bde9ab5d4b4e10e0d123
5	{"n": 5, "kind": "login"}	\\x232816909b5db2fa9a218f77a85be61d5f4f112f0b170810db1b51d603ff1431
5	{"n": 5, "kind": "login"}	\\x232816909b5db2fa9a218f77a85be61d5f4f112f0b170810db1b51d603ff1431
6	{"n": 6, "kind": "login"}	\\xeb0544b3879818fc4a519fd896ab4177e2972d547b70f085c8b881732f2b2b9b
6	{"n": 6, "kind": "login"}	\\xeb0544b3879818fc4a519fd896ab4177e2972d547b70f085c8b881732f2b2b9b
7	{"n": 7, "kind": "login"}	\\xee4487b7a8dd3bc69b8bf26a47548e56e5ac7a17fe1a30b1d48db3c5eea1c0b6
7	{"n": 7, "kind": "login"}	\\xee4487b7a8dd3bc69b8bf26a47548e56e5ac7a17fe1a30b1d48db3c5eea1c0b6
8	{"n": 8, "kind": "login"}	\\xaaf957762a8349fd539e6cff1a1fbdbf0adca6c13b26c7eeba49916d38cfdd4a
8	{"n": 8, "kind": "login"}	\\xaaf957762a8349fd539e6cff1a1fbdbf0adca6c13b26c7eeba49916d38cfdd4a
9	{"n": 9, "kind": "login"}	\\x898598eb999b26a0357b1d007da0c38c639bac6ed904ceb16ecad62273eec0d8
9	{"n": 9, "kind": "login"}	\\x898598eb999b26a0357b1d007da0c38c639bac6ed904ceb16ecad62273eec0d8
10	{"n": 10, "kind": "login"}	\\x24edd73921f8051691ca92be66425551c4da28ebe63117fe2d74589bc41a172e
10	{"n": 10, "kind": "login"}	\\x24edd73921f8051691ca92be66425551c4da28ebe63117fe2d74589bc41a172e
11	{"n": 11, "kind": "login"}	\\x0a5cd25263121d075acfdbe0a658865efbb4e60d04ca0f96fe2025aaf48dfd62
11	{"n": 11, "kind": "login"}	\\x0a5cd25263121d075acfdbe0a658865efbb4e60d04ca0f96fe2025aaf48dfd62
12	{"n": 12, "kind": "login"}	\\xe4c62785962ebada2ef0bbe7e9c2136abc4124a19b55a828cd524569ab16d48e
12	{"n": 12, "kind": "login"}	\\xe4c62785962ebada2ef0bbe7e9c2136abc4124a19b55a828cd524569ab16d48e
13	{"n": 13, "kind": "login"}	\\xf6d7b56e555461b972275d5baa58eddf80fa05ac3da32b69fa1177f9e378cf26
13	{"n": 13, "kind": "login"}	\\xf6d7b56e555461b972275d5baa58eddf80fa05ac3da32b69fa1177f9e378cf26
14	{"n": 14, "kind": "login"}	\\x94d2cf2914eaef1eceaa9a3fd2416a21efbddc645a75541ee619946ac14f4b14
14	{"n": 14, "kind": "login"}	\\x94d2cf2914eaef1eceaa9a3fd2416a21efbddc645a75541ee619946ac14f4b14
15	{"n": 15, "kind": "login"}	\\xdf65c1ed5fbdc50df9e4f29515f2bb5fbcd96f48d9445990e6b9246bc579564a
15	{"n": 15, "kind": "login"}	\\xdf65c1ed5fbdc50df9e4f29515f2bb5fbcd96f48d9445990e6b9246bc579564a
16	{"n": 16, "kind": "login"}	\\x2bacec8d5941035f3b7e0e5df5f41677d4520f94710de2ebe9befa71a863e199
16	{"n": 16, "kind": "login"}	\\x2bacec8d5941035f3b7e0e5df5f41677d4520f94710de2ebe9befa71a863e199
17	{"n": 17, "kind": "login"}	\\x6b8328f3746e5aaaab69a0eafde0913666e86db37929958475f6e047970ad51e
17	{"n": 17, "kind": "login"}	\\x6b8328f3746e5aaaab69a0eafde0913666e86db37929958475f6e047970ad51e
18	{"n": 18, "kind": "login"}	\\x97b69e16c49c1710b41b52a82c4e4654d7a9a456fad3f402848f6f219251dfba
18	{"n": 18, "kind": "login"}	\\x97b69e16c49c1710b41b52a82c4e4654d7a9a456fad3f402848f6f219251dfba
19	{"n": 19, "kind": "login"}	\\x960543c6ed2a8b8d126cbe93c6eacb4740e42ae8e175c376a28fc116e7d5972b
19	{"n": 19, "kind": "login"}	\\x960543c6ed2a8b8d126cbe93c6eacb4740e42ae8e175c376a28fc116e7d5972b
20	{"n": 20, "kind": "login"}	\\x51f0e385f08c3b20e156f9f32cf629414606b3251a6c538db07ec53ad650cae4
20	{"n": 20, "kind": "login"}	\\x51f0e385f08c3b20e156f9f32cf629414606b3251a6c538db07ec53ad650cae4
21	{"n": 21, "kind": "login"}	\\x70faf24e8f4f2048e03c114fc7c72f07d01d58c7d3805e2dee0aebbb27764b9f
21	{"n": 21, "kind": "login"}	\\x70faf24e8f4f2048e03c114fc7c72f07d01d58c7d3805e2dee0aebbb27764b9f
22	{"n": 22, "kind": "login"}	\\x290088f80988f1e05f63387bfc2388b18d8aacfd8e812fddb0cdba35aa3570bd
22	{"n": 22, "kind": "login"}	\\x290088f80988f1e05f63387bfc2388b18d8aacfd8e812fddb0cdba35aa3570bd
23	{"n": 23, "kind": "login"}	\\xdc76a1fe618a4e5808767d73dae14c2bf0c119cdfa17c555c6b200fba79eac4a
23	{"n": 23, "kind": "login"}	\\xdc76a1fe618a4e5808767d73dae14c2bf0c119cdfa17c555c6b200fba79eac4a
24	{"n": 24, "kind": "login"}	\\x0aad766bdabfa6b99651a198c080015d4506dbad2c9276efcb2d6e7892ab63e5
24	{"n": 24, "kind": "login"}	\\x0aad766bdabfa6b99651a198c080015d4506dbad2c9276efcb2d6e7892ab63e5
25	{"n": 25, "kind": "login"}	\\x5ef74d7e665c92c17f0ff16f39dd29bdecdd663a27ae4b65094f5e482a3d3351
25	{"n": 25, "kind": "login"}	\\x5ef74d7e665c92c17f0ff16f39dd29bdecdd663a27ae4b65094f5e482a3d3351
26	{"n": 26, "kind": "login"}	\\xb386f15f890985d630e813f76cc911b208fd0f2a14d9aab196f0c0fe4eeb60c1
26	{"n": 26, "kind": "login"}	\\xb386f15f890985d630e813f76cc911b208fd0f2a14d9aab196f0c0fe4eeb60c1
27	{"n": 27, "kind": "login"}	\\xaffdc071513491f650dab6255346484e7e432bac234267fac259ac1b1402c8e5
27	{"n": 27, "kind": "login"}	\\xaffdc071513491f650dab6255346484e7e432bac234267fac259ac1b1402c8e5
28	{"n": 28, "kind": "login"}	\\x3f486ab7bf6fe1ead50d4a301c428e2c50dbe798ee5fd8a33942fe477d5b7993
28	{"n": 28, "kind": "login"}	\\x3f486ab7bf6fe1ead50d4a301c428e2c50dbe798ee5fd8a33942fe477d5b7993
29	{"n": 29, "kind": "login"}	\\xb41b86fab14d0b0ee8df34bc909497f62f126c14a499da9a767f019a6633d43e
29	{"n": 29, "kind": "login"}	\\xb41b86fab14d0b0ee8df34bc909497f62f126c14a499da9a767f019a6633d43e
30	{"n": 30, "kind": "login"}	\\xada6b6d78372ff0f805e9bd95535033b6b4b92d9e0f249005628c80017371107
30	{"n": 30, "kind": "login"}	\\xada6b6d78372ff0f805e9bd95535033b6b4b92d9e0f249005628c80017371107
31	{"n": 31, "kind": "login"}	\\xeabaafc3ade5422e4c4ed615155239cf04fe33f108fe9db3e548f5e73fe34375
31	{"n": 31, "kind": "login"}	\\xeabaafc3ade5422e4c4ed615155239cf04fe33f108fe9db3e548f5e73fe34375
32	{"n": 32, "kind": "login"}	\\xffda304685fa6d5ae135b63d321035723fb5736ec150d34f96275fe52b5124a4
32	{"n": 32, "kind": "login"}	\\xffda304685fa6d5ae135b63d321035723fb5736ec150d34f96275fe52b5124a4
33	{"n": 33, "kind": "login"}	\\x88172dc0e2a356daf4c61f146f261ef3996c0dcded9b109f2b68a02efb164abe
33	{"n": 33, "kind": "login"}	\\x88172dc0e2a356daf4c61f146f261ef3996c0dcded9b109f2b68a02efb164abe
34	{"n": 34, "kind": "login"}	\\xf947921889861b2f279baa9cdfa38e417ef73e757654c860d770386a04b95010
34	{"n": 34, "kind": "login"}	\\xf947921889861b2f279baa9cdfa38e417ef73e757654c860d770386a04b95010
35	{"n": 35, "kind": "login"}	\\x6538946a46e9027646170698eb7e274c8154c730112019a9ca49d7324f3c3f15
35	{"n": 35, "kind": "login"}	\\x6538946a46e9027646170698eb7e274c8154c730112019a9ca49d7324f3c3f15
36	{"n": 36, "kind": "login"}	\\x19c1988eebc5741e8258475e54777aa49916bf978fe46880542aa93baba2dc73
36	{"n": 36, "kind": "login"}	\\x19c1988eebc5741e8258475e54777aa49916bf978fe46880542aa93baba2dc73
37	{"n": 37, "kind": "login"}	\\x9520c5d42563c755ad240ecc49de07498d676c3476876cb5388ee995bff166c0
37	{"n": 37, "kind": "login"}	\\x9520c5d42563c755ad240ecc49de07498d676c3476876cb5388ee995bff166c0
38	{"n": 38, "kind": "login"}	\\xa1a1f4373f1aeaef74fba6a448530bf2b53d7e283b33c108b5b154450c2934c1
38	{"n": 38, "kind": "login"}	\\xa1a1f4373f1aeaef74fba6a448530bf2b53d7e283b33c108b5b154450c2934c1
39	{"n": 39, "kind": "login"}	\\x017d165bc0859290659a8254c3be687fc4f469d29640ac0af7c9ff565bba6f0e
39	{"n": 39, "kind": "login"}	\\x017d165bc0859290659a8254c3be687fc4f469d29640ac0af7c9ff565bba6f0e
40	{"n": 40, "kind": "login"}	\\x7692d9977731bb15f92711c086005bbe3af7362c2944a54ab40fb749f688f3ac
40	{"n": 40, "kind": "login"}	\\x7692d9977731bb15f92711c086005bbe3af7362c2944a54ab40fb749f688f3ac
41	{"n": 41, "kind": "login"}	\\x4ee30fb906e6236d7c7ac13d7fd605a2a1999f464b44647f818c1ee6a476bd5f
41	{"n": 41, "kind": "login"}	\\x4ee30fb906e6236d7c7ac13d7fd605a2a1999f464b44647f818c1ee6a476bd5f
42	{"n": 42, "kind": "login"}	\\x1300d8de7ffafc9d2ffe13081c3324b618bf3b7d29699b0fb4ecc71568c88e8c
42	{"n": 42, "kind": "login"}	\\x1300d8de7ffafc9d2ffe13081c3324b618bf3b7d29699b0fb4ecc71568c88e8c
43	{"n": 43, "kind": "login"}	\\x7d2a4f40f557bc796edb5be9a733fed56525a1d8688b6b91071951303f04fff1
43	{"n": 43, "kind": "login"}	\\x7d2a4f40f557bc796edb5be9a733fed56525a1d8688b6b91071951303f04fff1
44	{"n": 44, "kind": "login"}	\\xbfc86dbaa79706d2d721b9d97f734a35573879e030e4b5f93a683d91359bdbfd
44	{"n": 44, "kind": "login"}	\\xbfc86dbaa79706d2d721b9d97f734a35573879e030e4b5f93a683d91359bdbfd
45	{"n": 45, "kind": "login"}	\\x5a24042cc668ecbec400185494d9c4f3cf008f60f7d57d52f5e6347cfbad91e0
45	{"n": 45, "kind": "login"}	\\x5a24042cc668ecbec400185494d9c4f3cf008f60f7d57d52f5e6347cfbad91e0
46	{"n": 46, "kind": "login"}	\\x82b33e22178d1f652b648d42305171e7abd5936e1ae085ba6318c7efe5cee5bc
46	{"n": 46, "kind": "login"}	\\x82b33e22178d1f652b648d42305171e7abd5936e1ae085ba6318c7efe5cee5bc
47	{"n": 47, "kind": "login"}	\\x83f65a990790a1b805ab678a82ee09ab35502672c108052a78929dfd3d79987b
47	{"n": 47, "kind": "login"}	\\x83f65a990790a1b805ab678a82ee09ab35502672c108052a78929dfd3d79987b
48	{"n": 48, "kind": "login"}	\\x3be34c7a27d9335fd3afd6ef75ed4009fbb6452038bdffbbb31aaca92fa3c67c
48	{"n": 48, "kind": "login"}	\\x3be34c7a27d9335fd3afd6ef75ed4009fbb6452038bdffbbb31aaca92fa3c67c
49	{"n": 49, "kind": "login"}	\\xa4e1ec9b77af8135a16e7eb7f435d0f9dccd4edd86fb28f6eb426d1cfce6eef0
49	{"n": 49, "kind": "login"}	\\xa4e1ec9b77af8135a16e7eb7f435d0f9dccd4edd86fb28f6eb426d1cfce6eef0
50	{"n": 50, "kind": "login"}	\\x3f8ab5bfd33018a5927fa4a5408c63d965b5e90359a92aed33ddcc2dee9395c9
