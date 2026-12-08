export function rulingHeading(holdCount: number | undefined, parkCount: number | undefined, stuckRunCount: number) {
  return holdCount === 0 && parkCount === 0 && stuckRunCount > 0
    ? 'NEEDS YOUR ACTION'
    : 'NEEDS YOUR RULING';
}
