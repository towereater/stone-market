CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    name TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    phone TEXT,
    company TEXT,
    vat_number TEXT,
    website TEXT,
    bio TEXT,
    city TEXT,
    country TEXT,
    avatar_url TEXT,
    verified BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS listings (
    id TEXT PRIMARY KEY,
    seller_id TEXT NOT NULL REFERENCES users(id),
    title TEXT NOT NULL,
    material TEXT NOT NULL,
    category TEXT NOT NULL CHECK (category IN ('marble', 'granite', 'quartzite', 'travertine', 'onyx', 'limestone', 'slate', 'engineered')),
    finish TEXT NOT NULL CHECK (finish IN ('polished', 'honed', 'brushed', 'leathered', 'flamed', 'sawn')),
    origin TEXT,
    block_number TEXT,
    book_matched BOOLEAN NOT NULL DEFAULT FALSE,
    dimensions JSONB NOT NULL,
    slabs INTEGER NOT NULL CHECK (slabs >= 0),
    price NUMERIC(14, 2) NOT NULL CHECK (price > 0),
    price_unit TEXT NOT NULL CHECK (price_unit IN ('sqm', 'slab')),
    currency CHAR(3) NOT NULL DEFAULT 'EUR',
    negotiable BOOLEAN NOT NULL DEFAULT FALSE,
    location JSONB NOT NULL,
    description TEXT,
    images JSONB NOT NULL DEFAULT '[]',
    documents JSONB NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('draft', 'active', 'reserved', 'sold', 'archived')),
    featured BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS listings_public_created_idx ON listings (status, created_at DESC);
CREATE INDEX IF NOT EXISTS listings_seller_created_idx ON listings (seller_id, created_at DESC);
CREATE INDEX IF NOT EXISTS listings_category_finish_idx ON listings (category, finish);
CREATE INDEX IF NOT EXISTS listings_country_idx ON listings ((jsonb_extract_path_text(location, 'country')));
CREATE TABLE IF NOT EXISTS orders (
    id TEXT PRIMARY KEY,
    reference TEXT NOT NULL UNIQUE,
    listing_id TEXT NOT NULL REFERENCES listings(id),
    listing_snapshot JSONB NOT NULL,
    quantity INTEGER NOT NULL CHECK (quantity > 0),
    unit_price NUMERIC(14, 2) NOT NULL,
    price_unit TEXT NOT NULL CHECK (price_unit IN ('sqm', 'slab')),
    currency CHAR(3) NOT NULL DEFAULT 'EUR',
    subtotal NUMERIC(14, 2) NOT NULL,
    shipping_cost NUMERIC(14, 2) NOT NULL DEFAULT 0,
    total NUMERIC(14, 2) NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'confirmed', 'in_production', 'shipped', 'delivered', 'cancelled')),
    buyer_id TEXT NOT NULL REFERENCES users(id),
    seller_id TEXT NOT NULL REFERENCES users(id),
    shipping_address TEXT,
    notes TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS orders_buyer_created_idx ON orders (buyer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS orders_seller_created_idx ON orders (seller_id, created_at DESC);