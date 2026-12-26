-- +migrate Up
ALTER TABLE machine_sample ADD COLUMN low_power INTEGER CHECK (low_power IN (0, 1));

-- +migrate StatementBegin
CREATE TRIGGER journal_machine_low_power AFTER INSERT ON machine_sample
    WHEN NEW.low_power IS NOT NULL AND NEW.low_power != coalesce((SELECT low_power FROM machine_sample
        WHERE at < NEW.at AND low_power IS NOT NULL ORDER BY at DESC LIMIT 1), 0) BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'machine.low_power', 'patrol', json_object('on', NEW.low_power));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_machine_low_power;
ALTER TABLE machine_sample DROP COLUMN low_power;
