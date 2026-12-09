//! Sample crate the shared Rust workflow is tested on.

/// Limits `value` to `[low, high]`; `None` when the range is empty.
pub fn clamp(value: i64, low: i64, high: i64) -> Option<i64> {
    if low > high {
        return None;
    }
    Some(value.max(low).min(high))
}

/// Sum of the even numbers.
pub fn sum_even(values: &[i64]) -> i64 {
    values.iter().filter(|v| *v % 2 == 0).sum()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn clamps() {
        assert_eq!(clamp(5, 0, 10), Some(5));
        assert_eq!(clamp(-1, 0, 10), Some(0));
        assert_eq!(clamp(11, 0, 10), Some(10));
        assert_eq!(clamp(1, 5, 0), None);
    }

    #[test]
    fn sums_even() {
        assert_eq!(sum_even(&[1, 2, 3, 4]), 6);
        assert_eq!(sum_even(&[]), 0);
    }
}
