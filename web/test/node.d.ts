// The few parts of Node.js that the tests use.
declare module 'node:test' {
  export default function test(name: string, run: () => void | Promise<void>): void
}
declare module 'node:assert/strict' {
  const assert: {
    (value: unknown, message?: string): asserts value
    equal(actual: unknown, expected: unknown, message?: string): void
    notEqual(actual: unknown, expected: unknown, message?: string): void
    deepEqual(actual: unknown, expected: unknown, message?: string): void
    rejects(run: () => Promise<unknown>, check: (error: unknown) => boolean): Promise<void>
  }
  export default assert
}
