import pytest

from sample.calc import clamp, mean


def test_clamp_inside() -> None:
    assert clamp(5, 0, 10) == 5


def test_clamp_edges() -> None:
    assert clamp(-1, 0, 10) == 0
    assert clamp(11, 0, 10) == 10
    assert clamp(10, 0, 10) == 10


def test_clamp_bad_range() -> None:
    with pytest.raises(ValueError):
        clamp(1, 5, 0)


def test_mean() -> None:
    assert mean([1.0, 2.0, 3.0]) == 2.0


def test_mean_empty() -> None:
    with pytest.raises(ValueError):
        mean([])
