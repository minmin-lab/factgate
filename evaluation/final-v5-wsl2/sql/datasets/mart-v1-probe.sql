-- Fingerprint of the mart-v1 dataset (mart-v1-generate.sql), so a run can bind
-- to the exact data it measured. Order-independent and deterministic: the
-- checksum is the sum of a 64-bit hash of each row's text form.
--
--   psql -At -F '|' -f mart-v1-probe.sql
--
-- Prints one line:
--   months|rows|blocks|columns|sum_measure_1|row_checksum|status_rows|status_row_sum|fingerprint
-- where fingerprint is the md5 of the eight values before it joined with '|'.
WITH facts AS (
    SELECT count(DISTINCT r.order_month) AS months,
           count(*) AS rows,
           count(DISTINCT (r.order_month, r.region, r.channel, r.account_type)) AS blocks,
           (SELECT count(*) FROM information_schema.columns
             WHERE table_schema = 'mart' AND table_name = 'final_v5_mart_rows') AS columns,
           coalesce(sum(r.measure_1), 0) AS sum_measure_1,
           coalesce(sum(hashtextextended(r::text, 0)::numeric), 0) AS row_checksum
    FROM mart.final_v5_mart_rows AS r
), status AS (
    SELECT count(*) AS status_rows, coalesce(sum(row_count), 0) AS status_row_sum
    FROM mart.final_v5_mart_status
)
SELECT f.months, f.rows, f.blocks, f.columns, f.sum_measure_1, f.row_checksum,
       s.status_rows, s.status_row_sum,
       md5(concat_ws('|', f.months, f.rows, f.blocks, f.columns, f.sum_measure_1, f.row_checksum,
                     s.status_rows, s.status_row_sum)) AS fingerprint
FROM facts AS f CROSS JOIN status AS s;
