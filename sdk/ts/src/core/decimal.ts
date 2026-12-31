// The JSON number grammar: a decimal's wire form is a JSON number or, for an
// exact value, a string in that grammar (shopspring's decimal marshals one).
const DECIMAL = /^-?(0|[1-9][0-9]*)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$/;

/** The most digits a decimal holds in plain notation (Go core.MaxDecimalDigits). */
const MAX_DECIMAL_DIGITS = 1000;

const INT32_MIN = -2147483648;
const INT32_MAX = 2147483647;

/**
 * A decimal is a finite number, a bigint, or a string in the JSON number
 * grammar whose plain notation, leading and trailing zeros dropped, has at
 * most 1000 digits — the values Go core.DecimalText accepts.
 */
export function isDecimal(value: unknown): value is number | bigint | string {
  if (typeof value === "number") return Number.isFinite(value);
  if (typeof value !== "string" && typeof value !== "bigint") return false;
  const match = DECIMAL.exec(String(value));
  if (!match) return false;
  const intPart = match[1] ?? "";
  const frac = match[2] ?? "";
  const exp = match[3] === undefined ? 0 : Number(match[3]);
  if (exp < INT32_MIN || exp > INT32_MAX) return false;
  return plainWidth(intPart + frac, intPart.length + exp) <= MAX_DECIMAL_DIGITS;
}

/**
 * Order two decimals exactly, as Go core.CompareDecimals does: -1, 0 or 1,
 * or undefined when either is not a decimal (isDecimal). A number compares
 * as its shortest round-trip text, the value it holds.
 */
export function compareDecimals(a: unknown, b: unknown): -1 | 0 | 1 | undefined {
  if (!isDecimal(a) || !isDecimal(b)) return undefined;
  const x = decimalParts(a);
  const y = decimalParts(b);
  // Both are within 1000 plain digits, so the scale between them is too.
  const exp = Math.min(x.exp, y.exp);
  const xs = x.coefficient * 10n ** BigInt(x.exp - exp);
  const ys = y.coefficient * 10n ** BigInt(y.exp - exp);
  if (xs === ys) return 0;
  return xs < ys ? -1 : 1;
}

/**
 * Whether a numeric(precision, scale) column holds a decimal as it is, a
 * whole number of 10^-scale of at most precision digits, as the server
 * checks it. A value that is no decimal (isDecimal) is not its to judge.
 */
export function fitsNumeric(value: unknown, precision: number, scale: number): boolean {
  if (!isDecimal(value)) return true;
  const { digits, exp } = significantDigits(String(value));
  if (digits === "") return true;
  return exp >= -scale && digits.length + exp + scale <= precision;
}

/**
 * The exact integer a decimal string holds ("9007199254740993", "1.0",
 * "1e3"), or undefined when it is no decimal (isDecimal) or not integral
 * ("1.5") — what Go corevalue.NormalizeInt accepts as an integer's text.
 */
export function decimalInteger(text: string): bigint | undefined {
  if (!isDecimal(text)) return undefined;
  const { coefficient, exp } = decimalParts(text);
  return exp >= 0 ? coefficient * 10n ** BigInt(exp) : undefined;
}

/**
 * Whether a JavaScript number holds what a JSON number's text says, however
 * it spells it ("1.0" and "1e0" are 1): false for one JSON.parse would round
 * ("9007199254740993"), overflow ("1e400") or underflow ("1e-400"). A double
 * is taken to hold the number its own shortest text says, the text Go and
 * JavaScript write it as.
 */
export function heldByNumber(text: string): boolean {
  const number = Number(text);
  if (!Number.isFinite(number)) return false;
  const said = significantDigits(text);
  const held = significantDigits(String(number));
  return said.digits === held.digits && said.exp === held.exp;
}

// decimalParts reads a decimal as coefficient × 10^exp, exp the greatest it
// can be; zero has exponent 0, whatever it was written with ("0e9").
function decimalParts(value: number | bigint | string): { coefficient: bigint; exp: number } {
  const text = String(value);
  const { digits, exp } = significantDigits(text);
  const magnitude = BigInt(digits);
  return { coefficient: text.startsWith("-") ? -magnitude : magnitude, exp };
}

// significantDigits is a decimal's magnitude, digits × 10^exp, its digits
// without the zeros at either end: one pair however the text spells it, ""
// and 0 for zero.
function significantDigits(text: string): { digits: string; exp: number } {
  const match = DECIMAL.exec(text);
  if (!match) throw new Error(`not a decimal: ${text}`);
  const frac = match[2] ?? "";
  const written = (match[1] ?? "") + frac;
  let start = 0;
  while (written[start] === "0") start++;
  if (start === written.length) return { digits: "", exp: 0 };
  let end = written.length;
  while (written[end - 1] === "0") end--;
  const exp = (match[3] === undefined ? 0 : Number(match[3])) - frac.length + (written.length - end);
  return { digits: written.slice(start, end), exp };
}

// plainWidth is the digit count of digits × 10^(point − digits.length) in
// plain notation: the "0" of "0.…" and the zeros between the point and the
// first significant digit included, as Go's renderDecimal counts them.
function plainWidth(digits: string, point: number): number {
  let lead = 0;
  while (lead < digits.length && digits[lead] === "0") lead++;
  if (lead === digits.length) return 1;
  let trail = digits.length;
  while (digits[trail - 1] === "0") trail--;
  const significant = trail - lead;
  const at = point - lead;
  if (at <= 0) return 1 - at + significant;
  return Math.max(at, significant);
}
