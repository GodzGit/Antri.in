CREATE TABLE loket (
    id BIGSERIAL PRIMARY KEY,
    layanan_id BIGINT NOT NULL REFERENCES layanan(id) ON DELETE CASCADE,
    nama VARCHAR(50) NOT NULL,
    petugas_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    status VARCHAR(20) DEFAULT 'tutup' NOT NULL CHECK (status IN ('buka', 'tutup')),
    created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL
);