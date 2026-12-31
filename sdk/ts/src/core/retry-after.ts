const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// The three forms of an HTTP date a recipient reads (RFC 9110, section
// 5.6.7), all in GMT: the one senders write, then the obsolete RFC 850 and
// asctime forms. Date.parse reads much that is none of them ("1" is a day in
// 2001), and an asctime date in the local time zone.
const HTTP_DATES = [
  /^[A-Z][a-z]{2}, (?<day>\d{2}) (?<month>[A-Z][a-z]{2}) (?<year>\d{4}) (?<time>\d{2}:\d{2}:\d{2}) GMT$/,
  /^[A-Z][a-z]+day, (?<day>\d{2})-(?<month>[A-Z][a-z]{2})-(?<year>\d{2}) (?<time>\d{2}:\d{2}:\d{2}) GMT$/,
  /^[A-Z][a-z]{2} (?<month>[A-Z][a-z]{2}) (?<day>[ \d]\d) (?<time>\d{2}:\d{2}:\d{2}) (?<year>\d{4})$/,
];

// fullYear is the year two digits name, as Go's time.Parse reads them: 69 to
// 99 in the 1900s, and 00 to 68 in the 2000s.
function fullYear(digits: string): string {
  if (digits.length === 4) return digits;
  return Number(digits) >= 69 ? `19${digits}` : `20${digits}`;
}

// parseHTTPDate is the time text names, in milliseconds since the epoch, or
// undefined when it is no HTTP date.
function parseHTTPDate(text: string | null): number | undefined {
  if (text === null) return undefined;
  for (const form of HTTP_DATES) {
    const parts = form.exec(text)?.groups;
    if (parts === undefined) continue;
    const { day = "", month = "", year = "", time = "" } = parts;
    const monthNumber = String(MONTHS.indexOf(month) + 1).padStart(2, "0");
    const dayNumber = day.trim().padStart(2, "0");
    const at = new Date(`${fullYear(year)}-${monthNumber}-${dayNumber}T${time}.000Z`);
    // A day past its month's end is the next month's to some runtimes.
    const isDate = !Number.isNaN(at.getTime()) && at.getUTCDate() === Number(dayNumber);
    return isDate ? at.getTime() : undefined;
  }
  return undefined;
}

/**
 * The wait headers' `Retry-After` asks for (RFC 9110, section 10.2.3), in
 * milliseconds: its seconds, or the time from the answer to its date. The
 * answer's time is its `Date`, the server's own clock, and otherwise
 * received, when it arrived. Undefined for a field that is missing or neither
 * form.
 */
export function readRetryAfter(headers: Headers, received: number): number | undefined {
  const text = headers.get("Retry-After");
  if (text === null) return undefined;
  if (/^\d+$/.test(text)) return Math.min(Number(text) * 1000, Number.MAX_SAFE_INTEGER);
  const until = parseHTTPDate(text);
  if (until === undefined) return undefined;
  const answered = parseHTTPDate(headers.get("Date")) ?? received;
  return Math.max(until - answered, 0);
}
