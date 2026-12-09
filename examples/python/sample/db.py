"""A database call for the Testcontainers example (HOME-17)."""

from typing import Any

from psycopg import sql


def count_rows(conn: Any, table: str) -> int:
    """Rows in table. The name is quoted as an identifier, never pasted into the SQL."""
    query = sql.SQL("SELECT count(*) FROM {}").format(sql.Identifier(table))
    with conn.cursor() as cur:
        # nosemgrep: psycopg.sql composes with a quoted Identifier; the SQLAlchemy
        # raw-query rule reads .format() as string building.
        cur.execute(query)  # nosemgrep
        row = cur.fetchone()
    return int(row[0])
