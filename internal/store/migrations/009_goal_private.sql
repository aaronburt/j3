-- Details a goal's check-ins need but the screens never show, such as a body weight.
ALTER TABLE goals ADD COLUMN private_details TEXT NOT NULL DEFAULT '';
