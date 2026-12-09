//! Fails clippy -D warnings on purpose (needless_return), to prove the gate works.

pub fn double(x: i64) -> i64 {
    return x * 2;
}
