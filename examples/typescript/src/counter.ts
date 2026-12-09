/** Next value of the counter, wrapping at max. */
export function next(value: number, max: number): number {
  if (max <= 0) throw new RangeError("max must be positive");
  return value + 1 >= max ? 0 : value + 1;
}
