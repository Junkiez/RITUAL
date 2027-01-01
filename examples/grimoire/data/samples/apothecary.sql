-- An apothecary: what it has in stock, what it brews, and who buys it.
BEGIN;

CREATE TABLE ingredients (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL CHECK (kind IN ('herb', 'mineral', 'essence', 'creature')),
  grams REAL NOT NULL DEFAULT 0 CHECK (grams >= 0),
  price REAL NOT NULL, -- for a gram
  picked DATE
);
INSERT INTO ingredients VALUES
  (1, 'moonwort', 'herb', 820, 0.35, '2024-03-02'), (2, 'nightshade', 'herb', 140, 1.2, '2024-02-11'),
  (3, 'silver dust', 'mineral', 60.5, 4.8, NULL), (4, 'dragon scale', 'creature', 12, 38, '2023-11-20'),
  (5, 'distilled fog', 'essence', 300, 0.9, '2024-03-10'), (6, 'mandrake', 'herb', 95, 2.6, '2024-01-29'),
  (7, 'salt of tears', 'mineral', 410, 0.15, NULL), (8, 'owl feather', 'creature', 33, 3.1, '2024-02-27'),
  (9, 'last light', 'essence', 7.25, 52, '2023-12-21'), (10, 'wolfsbane', 'herb', 210, 1.05, '2024-02-19'),
  (11, 'iron filings', 'mineral', 1500, 0.04, NULL), (12, 'toad slime', 'creature', 180, 0.7, '2024-03-08');

CREATE TABLE potions (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, price REAL NOT NULL CHECK (price > 0), hours INTEGER NOT NULL);
INSERT INTO potions VALUES
  (1, 'Quiet Sleep', 12.5, 3), (2, 'Second Sight', 48, 9), (3, 'Thick Skin', 95, 24), (4, 'Small Luck', 20, 5),
  (5, 'Forgetting', 33, 7), (6, 'Warm Hands', 6.5, 1), (7, 'Long Night', 140, 72), (8, 'Honest Tongue', 27, 6);

CREATE TABLE recipes (
  potion INTEGER NOT NULL REFERENCES potions (id) ON DELETE CASCADE,
  ingredient INTEGER NOT NULL REFERENCES ingredients (id),
  grams REAL NOT NULL CHECK (grams > 0),
  PRIMARY KEY (potion, ingredient)
);
INSERT INTO recipes VALUES
  (1, 1, 8), (1, 5, 5), (1, 7, 2), (2, 8, 3), (2, 3, 1.5), (2, 2, 2), (3, 4, 1), (3, 11, 40), (3, 7, 10), (4, 1, 4), (4, 12, 6), (4, 8, 1),
  (5, 5, 12), (5, 2, 3), (5, 10, 4), (6, 7, 5), (6, 12, 3), (7, 9, 1), (7, 1, 20), (7, 3, 2), (8, 6, 4), (8, 7, 6), (8, 10, 2);

CREATE TABLE customers (id INTEGER PRIMARY KEY, name TEXT NOT NULL, town TEXT NOT NULL, since DATE NOT NULL);
INSERT INTO customers
  SELECT i,
    split_part('Ada,Borin,Celeste,Doran,Edda,Faolan,Greta,Hale,Isolde,Joran', ',', 1 + i % 10) || ' ' ||
    split_part('Ashdown,Blackwater,Crane,Dusk,Ember,Fenwick,Gale', ',', 1 + i * 3 % 7),
    split_part('Ravenmoor,Saltmarsh,Underhill,Greyport', ',', 1 + (i + div(i, 10)) % 4),
    DATE '2019-01-01' + i * 37 % 1800
  FROM generate_series(1, 60) AS g(i);

CREATE TABLE orders (id INTEGER PRIMARY KEY, customer INTEGER NOT NULL REFERENCES customers (id), day DATE NOT NULL, paid BOOLEAN NOT NULL DEFAULT TRUE);
INSERT INTO orders
  SELECT i, 1 + i * 7919 % 60, DATE '2023-04-01' + i * 211 % 365, i % 11 <> 0
  FROM generate_series(1, 2000) AS g(i);

CREATE TABLE lines (
  "order" INTEGER NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
  potion INTEGER NOT NULL REFERENCES potions (id),
  bottles INTEGER NOT NULL CHECK (bottles BETWEEN 1 AND 20),
  PRIMARY KEY ("order", potion)
);
INSERT INTO lines
  SELECT o.id, p.id, 1 + (o.id * 13 + p.id * 5) % 6
  FROM orders AS o CROSS JOIN potions AS p
  WHERE (o.id * 31 + p.id * p.id * 17) % 7 < 2;

CREATE INDEX orders_by_customer ON orders (customer, day);
CREATE INDEX orders_by_day ON orders (day);
CREATE INDEX lines_by_potion ON lines (potion);

CREATE VIEW costs AS
  SELECT p.id, p.name, p.price, sum(r.grams * i.price) AS cost
  FROM potions AS p JOIN recipes AS r ON r.potion = p.id JOIN ingredients AS i ON i.id = r.ingredient
  GROUP BY p.id, p.name, p.price;

CREATE VIEW sales AS
  SELECT o.id AS "order", o.day, c.name AS customer, c.town, p.name AS potion, l.bottles, l.bottles * p.price AS total
  FROM orders AS o JOIN customers AS c ON c.id = o.customer JOIN lines AS l ON l."order" = o.id JOIN potions AS p ON p.id = l.potion;

COMMIT;
ANALYZE;
