-- Synthetic reporting mart for the declared-grain experiment (E1), mart-v1.
--
-- Deterministic: every value is an integer expression of the row's indices
-- (m, r, c, a, s) and the psql variable :seed. There is no random(), no clock
-- and no data-dependent ordering, so the same parameters give the same
-- relations on every run. Names and values are generic and synthetic.
--
-- Shape (defaults): per month 10 regions x 10 channels x 3 account types x
-- 1,740 segments = 522,000 rows in 300 blocks (month, region, channel,
-- account_type); 23 months = 12,006,000 rows in 6,900 blocks.
--
-- psql variables (all optional except months):
--   months    number of monthly partitions, from 2025-01 onwards (required)
--   wide      off (default): 9 columns; on: 36 columns (measure_4..measure_30 added)
--   seed      default 1
--   regions, channels, accounts, segments   default 10, 10, 3, 1740
--
--   psql -v ON_ERROR_STOP=1 -v months=4 -v wide=off -f mart-v1-generate.sql
--
-- Creates mart.final_v5_mart_rows (the row-level reporting relation; primary
-- key = the row entity key) and mart.final_v5_mart_status (one row per month).
-- Publication (frozen copy and per-block relation) is a separate step, see
-- evaluation/internal/finalv5mart.

\if :{?months}
\else
\echo 'mart-v1-generate.sql: -v months=N is required'
\quit 3
\endif
\if :{?wide}
\else
\set wide off
\endif
\if :{?seed}
\else
\set seed 1
\endif
\if :{?regions}
\else
\set regions 10
\endif
\if :{?channels}
\else
\set channels 10
\endif
\if :{?accounts}
\else
\set accounts 3
\endif
\if :{?segments}
\else
\set segments 1740
\endif

BEGIN;
CREATE SCHEMA IF NOT EXISTS mart;
DROP TABLE IF EXISTS mart.final_v5_mart_rows;
DROP TABLE IF EXISTS mart.final_v5_mart_status;

\if :wide
CREATE TABLE mart.final_v5_mart_rows (
    order_month date NOT NULL,
    region text NOT NULL,
    channel text NOT NULL,
    account_type text NOT NULL,
    segment text NOT NULL,
    department text NOT NULL,
    measure_1 bigint NOT NULL,
    measure_2 numeric(18,2) NOT NULL,
    measure_3 bigint NOT NULL,
    measure_4 bigint NOT NULL,
    measure_5 numeric(18,2) NOT NULL,
    measure_6 bigint NOT NULL,
    measure_7 numeric(18,2) NOT NULL,
    measure_8 bigint NOT NULL,
    measure_9 numeric(18,2) NOT NULL,
    measure_10 bigint NOT NULL,
    measure_11 numeric(18,2) NOT NULL,
    measure_12 bigint NOT NULL,
    measure_13 numeric(18,2) NOT NULL,
    measure_14 bigint NOT NULL,
    measure_15 numeric(18,2) NOT NULL,
    measure_16 bigint NOT NULL,
    measure_17 numeric(18,2) NOT NULL,
    measure_18 bigint NOT NULL,
    measure_19 numeric(18,2) NOT NULL,
    measure_20 bigint NOT NULL,
    measure_21 numeric(18,2) NOT NULL,
    measure_22 bigint NOT NULL,
    measure_23 numeric(18,2) NOT NULL,
    measure_24 bigint NOT NULL,
    measure_25 numeric(18,2) NOT NULL,
    measure_26 bigint NOT NULL,
    measure_27 numeric(18,2) NOT NULL,
    measure_28 bigint NOT NULL,
    measure_29 numeric(18,2) NOT NULL,
    measure_30 bigint NOT NULL
);
INSERT INTO mart.final_v5_mart_rows
SELECT (DATE '2025-01-01' + make_interval(months => m))::date,
       'R' || lpad(r::text, 2, '0'),
       'C' || lpad(c::text, 2, '0'),
       'A' || a::text,
       'S' || lpad(s::text, 4, '0'),
       'dept_a',
       100 + (m * 37 + r * 11 + c * 7 + a * 3 + s * 13 + :seed * 17) % 400,
       ((100 + (m * 37 + r * 11 + c * 7 + a * 3 + s * 13 + :seed * 17) % 400)
         * (80 + (r * 13 + c * 5 + s + :seed) % 120) / 100.0)::numeric(18,2),
       (m * 7 + r * 5 + c * 3 + a * 11 + s * 29 + :seed) % 1000,
       (s * 9 + r * 4 + c * 7 + a * 13 + m * 9 + :seed * 4) % 10007,
       (((s * 11 + r * 5 + c * 8 + a * 16 + m * 10 + :seed * 5) % 100003)::numeric / 100)::numeric(18,2),
       (s * 13 + r * 6 + c * 9 + a * 19 + m * 11 + :seed * 6) % 10007,
       (((s * 15 + r * 7 + c * 10 + a * 22 + m * 12 + :seed * 7) % 100003)::numeric / 100)::numeric(18,2),
       (s * 17 + r * 8 + c * 11 + a * 25 + m * 13 + :seed * 8) % 10007,
       (((s * 19 + r * 9 + c * 12 + a * 28 + m * 14 + :seed * 9) % 100003)::numeric / 100)::numeric(18,2),
       (s * 21 + r * 10 + c * 13 + a * 31 + m * 15 + :seed * 10) % 10007,
       (((s * 23 + r * 11 + c * 14 + a * 34 + m * 16 + :seed * 11) % 100003)::numeric / 100)::numeric(18,2),
       (s * 25 + r * 12 + c * 15 + a * 37 + m * 17 + :seed * 12) % 10007,
       (((s * 27 + r * 13 + c * 16 + a * 40 + m * 18 + :seed * 13) % 100003)::numeric / 100)::numeric(18,2),
       (s * 29 + r * 14 + c * 17 + a * 43 + m * 19 + :seed * 14) % 10007,
       (((s * 31 + r * 15 + c * 18 + a * 46 + m * 20 + :seed * 15) % 100003)::numeric / 100)::numeric(18,2),
       (s * 33 + r * 16 + c * 19 + a * 49 + m * 21 + :seed * 16) % 10007,
       (((s * 35 + r * 17 + c * 20 + a * 52 + m * 22 + :seed * 17) % 100003)::numeric / 100)::numeric(18,2),
       (s * 37 + r * 18 + c * 21 + a * 55 + m * 23 + :seed * 18) % 10007,
       (((s * 39 + r * 19 + c * 22 + a * 58 + m * 24 + :seed * 19) % 100003)::numeric / 100)::numeric(18,2),
       (s * 41 + r * 20 + c * 23 + a * 61 + m * 25 + :seed * 20) % 10007,
       (((s * 43 + r * 21 + c * 24 + a * 64 + m * 26 + :seed * 21) % 100003)::numeric / 100)::numeric(18,2),
       (s * 45 + r * 22 + c * 25 + a * 67 + m * 27 + :seed * 22) % 10007,
       (((s * 47 + r * 23 + c * 26 + a * 70 + m * 28 + :seed * 23) % 100003)::numeric / 100)::numeric(18,2),
       (s * 49 + r * 24 + c * 27 + a * 73 + m * 29 + :seed * 24) % 10007,
       (((s * 51 + r * 25 + c * 28 + a * 76 + m * 30 + :seed * 25) % 100003)::numeric / 100)::numeric(18,2),
       (s * 53 + r * 26 + c * 29 + a * 79 + m * 31 + :seed * 26) % 10007,
       (((s * 55 + r * 27 + c * 30 + a * 82 + m * 32 + :seed * 27) % 100003)::numeric / 100)::numeric(18,2),
       (s * 57 + r * 28 + c * 31 + a * 85 + m * 33 + :seed * 28) % 10007,
       (((s * 59 + r * 29 + c * 32 + a * 88 + m * 34 + :seed * 29) % 100003)::numeric / 100)::numeric(18,2),
       (s * 61 + r * 30 + c * 33 + a * 91 + m * 35 + :seed * 30) % 10007
FROM generate_series(0, :months - 1) AS m,
     generate_series(1, :regions) AS r,
     generate_series(1, :channels) AS c,
     generate_series(1, :accounts) AS a,
     generate_series(1, :segments) AS s;
\else
CREATE TABLE mart.final_v5_mart_rows (
    order_month date NOT NULL,
    region text NOT NULL,
    channel text NOT NULL,
    account_type text NOT NULL,
    segment text NOT NULL,
    department text NOT NULL,
    measure_1 bigint NOT NULL,
    measure_2 numeric(18,2) NOT NULL,
    measure_3 bigint NOT NULL
);
INSERT INTO mart.final_v5_mart_rows
SELECT (DATE '2025-01-01' + make_interval(months => m))::date,
       'R' || lpad(r::text, 2, '0'),
       'C' || lpad(c::text, 2, '0'),
       'A' || a::text,
       'S' || lpad(s::text, 4, '0'),
       'dept_a',
       100 + (m * 37 + r * 11 + c * 7 + a * 3 + s * 13 + :seed * 17) % 400,
       ((100 + (m * 37 + r * 11 + c * 7 + a * 3 + s * 13 + :seed * 17) % 400)
         * (80 + (r * 13 + c * 5 + s + :seed) % 120) / 100.0)::numeric(18,2),
       (m * 7 + r * 5 + c * 3 + a * 11 + s * 29 + :seed) % 1000
FROM generate_series(0, :months - 1) AS m,
     generate_series(1, :regions) AS r,
     generate_series(1, :channels) AS c,
     generate_series(1, :accounts) AS a,
     generate_series(1, :segments) AS s;
\endif

ALTER TABLE mart.final_v5_mart_rows
    ADD PRIMARY KEY (order_month, region, channel, account_type, segment);

CREATE TABLE mart.final_v5_mart_status (
    order_month date PRIMARY KEY,
    row_count bigint NOT NULL,
    block_count integer NOT NULL,
    load_status text NOT NULL
);
INSERT INTO mart.final_v5_mart_status
SELECT order_month, count(*), count(DISTINCT (region, channel, account_type)), 'loaded'
FROM mart.final_v5_mart_rows
GROUP BY order_month;
COMMIT;

ANALYZE mart.final_v5_mart_rows;
ANALYZE mart.final_v5_mart_status;
