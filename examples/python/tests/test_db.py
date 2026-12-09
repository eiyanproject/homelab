"""Integration test: a real PostgreSQL from Testcontainers (needs Docker)."""
import pytest

pytestmark = pytest.mark.integration


def test_count_rows_against_real_postgres() -> None:
    psycopg = pytest.importorskip("psycopg")
    from testcontainers.postgres import PostgresContainer

    from sample.db import count_rows

    with PostgresContainer("postgres:17.12-alpine", driver=None) as pg:
        with psycopg.connect(pg.get_connection_url()) as conn:
            with conn.cursor() as cur:
                cur.execute("CREATE TABLE items (id int)")
                cur.execute("INSERT INTO items VALUES (1), (2), (3)")
            assert count_rows(conn, "items") == 3
