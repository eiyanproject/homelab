"""Small functions with tests, so coverage and mutation tests have something to measure."""


def clamp(value: int, low: int, high: int) -> int:
    """Return value limited to [low, high]."""
    if low > high:
        raise ValueError("low must not be above high")
    return max(low, min(value, high))


def mean(values: list[float]) -> float:
    """Arithmetic mean; an empty list is an error."""
    if not values:
        raise ValueError("mean of nothing")
    return sum(values) / len(values)


def describe(n: int) -> str:
    """Untested on purpose: keeps coverage below 100 so the gate can be shown failing."""
    if n < 0:
        return "negative"
    if n == 0:
        return "zero"
    return "positive"
