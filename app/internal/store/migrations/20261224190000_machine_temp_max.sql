-- +migrate Up
ALTER TABLE machine_sample ADD COLUMN cpu_temp_max REAL;

-- +migrate Down
ALTER TABLE machine_sample DROP COLUMN cpu_temp_max;
