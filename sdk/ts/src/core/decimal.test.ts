import { expect, test } from "vitest";
import { compareDecimals, decimalInteger, fitsNumeric, heldByNumber, isDecimal } from "./decimal.js";

test("decimals are finite numbers or numeric strings in the JSON number grammar", () => {
  const valid = [
    0, -1, 10.25, 1e21, 5e-324, 0n, -9007199254740993n, 10n ** 999n,
    "0", "-0", "10", "10.50", "-1.5", "0.0012", "1e3", "1.5E+2", "125e-2", "0e9",
    "0.10000000000000001", "123456789012345678901234567890",
    "9".repeat(1000), "1e999", "1e-999", `1${"0".repeat(2000)}e-2000`,
  ];
  for (const value of valid) expect(isDecimal(value), String(value).slice(0, 40)).toBe(true);
});

test("non-decimals and decimals past 1000 plain digits are rejected", () => {
  const invalid = [
    null, undefined, true, {}, [], Number.NaN, Number.POSITIVE_INFINITY,
    "", "ten", "+1", ".5", "5.", "007", "--1", "0x10", "1/3", " 1", "1,5", "1e", "NaN", "Infinity",
    10n ** 1001n + 1n, "9".repeat(1001), "1e1000", "1e-1000", "1e99999999999", "0e2147483648",
  ];
  for (const value of invalid) {
    expect(isDecimal(value), typeof value === "string" ? value.slice(0, 40) : typeof value).toBe(false);
  }
});

test("decimals compare exactly, whatever their spelling", () => {
  const cases: [unknown, unknown, -1 | 0 | 1][] = [
    ["1", "1.0", 0], ["10.50", "1.05e1", 0], ["-0", "0e9", 0], [0.1, "0.1", 0],
    ["999.990000000000000001", "999.99", 1], ["0.001", "0.01", -1], ["-1.5", "-1.25", -1],
    ["-2", "1", -1], ["123456789012345678901234567890", "123456789012345678901234567889", 1],
    [1e21, "1e21", 0], [9007199254740993n, "9007199254740992", 1], [-5n, "-5.0", 0], [10n, 9, 1], [`1${"0".repeat(2000)}e-2000`, "1", 0], ["1e999", "1e-999", 1],
  ];
  for (const [a, b, want] of cases) expect(compareDecimals(a, b), `${String(a).slice(0, 20)} vs ${String(b)}`).toBe(want);
});

test("comparing a non-decimal is undefined", () => {
  for (const value of ["ten", Number.NaN, null, "1e1000"]) expect(compareDecimals(value, "1")).toBeUndefined();
});

test("a decimal fits a numeric column by the digits of its value", () => {
  const cases: [unknown, number, number, boolean][] = [
    ["999.99", 5, 2, true], ["-999.99", 5, 2, true], ["1.5000", 5, 2, true], ["1.005", 5, 2, false], ["1000", 5, 2, false],
    [0.1, 5, 2, true], ["0.000", 1, 0, true], ["1e2", 3, 0, true], ["1e999", 5, 2, false],
    ["1200", 2, -2, true], ["1250", 3, -2, false], ["0.0099", 2, 4, true], ["0.01", 2, 4, false],
    [999n, 5, 2, true], [1000n, 5, 2, false],
    ["ten", 5, 2, true],
  ];
  for (const [value, precision, scale, want] of cases) {
    expect(fitsNumeric(value, precision, scale), `${String(value)} in numeric(${String(precision)},${String(scale)})`).toBe(want);
  }
});

test("a decimal's integer is exact, and a fraction has none", () => {
  const cases: [string, bigint | undefined][] = [
    ["9007199254740993", 9007199254740993n], ["-9223372036854775808", -9223372036854775808n], ["18446744073709551615", 18446744073709551615n],
    ["1e3", 1000n], ["1.50e1", 15n], ["100", 100n], ["0.0", 0n], ["-0", 0n], ["1.5", undefined], ["1e-1", undefined], ["ten", undefined],
  ];
  for (const [text, want] of cases) expect(decimalInteger(text), text).toBe(want);
});

test("a number holds a JSON number whose digits its own shortest text says", () => {
  const held = [
    "0", "-0", "0.0", "0e9", "1", "-1", "1.0", "1.50", "1e0", "1E3", "100", "1e+21", "1e-7", "1e-07", "123e-20",
    "9007199254740991", "-9007199254740991", "9007199254740992", "9007199254740994", "1e22",
    "0.1", "0.30000000000000004", "5e-324", "2.2250738585072014e-308", "1.7976931348623157e+308", "3.4028235e+38",
    "123456789012345", "0.123456789012345",
  ];
  for (const text of held) expect(heldByNumber(text), text).toBe(true);
  const rounded = [
    "9007199254740993", "-9007199254740993", "9223372036854775807", "18446744073709551615", "9007199254740993.0", "9007199254740993e0",
    "0.1000000000000000055511151231257827", "0.12345678901234567890", "1234567890.12345678901", "1e400", "-1e400", "1e-400", "2e-324",
  ];
  for (const text of rounded) expect(heldByNumber(text), text).toBe(false);
});
