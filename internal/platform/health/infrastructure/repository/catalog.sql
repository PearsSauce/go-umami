-- 仅供 sqlc 解析可选扩展的现有系统视图，不参与迁移。
CREATE SCHEMA timescaledb_information;
CREATE TABLE timescaledb_information.jobs (job_id integer, proc_name name, hypertable_schema name, hypertable_name name);
CREATE TABLE timescaledb_information.job_stats (job_id integer, last_run_status text);
