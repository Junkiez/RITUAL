-- What run.rit runs. The second time, the counter goes on.
CREATE TABLE IF NOT EXISTS visits (id INTEGER PRIMARY KEY, words TEXT NOT NULL);
INSERT INTO visits (words) SELECT 'visit ' || (count(*) + 1) FROM visits;
SELECT * FROM visits ORDER BY id DESC LIMIT 5;

-- The first numbers of Fibonacci
WITH RECURSIVE f (n, a, b) AS (SELECT 1, 0, 1 UNION ALL SELECT n + 1, b, a + b FROM f WHERE n < 10)
SELECT n, a AS fibonacci, round(CAST(b AS REAL) / NULLIF(a, 0), 5) AS ratio FROM f;
