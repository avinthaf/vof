// The API takes days:hours:minutes. People type things like 1h33m.
const short = /^(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?$/;
const full = /^\d{1,4}:([01]\d|2[0-3]):[0-5]\d$/;
const two = (n: number) => String(n).padStart(2, '0');

// toApi returns null when the text isn't an amount of time.
export function toApi(typed: string): string | null {
  const text = typed.toLowerCase().replace(/\s+/g, '');
  if (full.test(text)) return text;
  const parts = text.match(short);
  if (!text || !parts) return null;
  const [days, hours, minutes] = parts.slice(1).map((p) => Number(p ?? 0));
  const total = (days * 24 + hours) * 60 + minutes;
  const wholeDays = Math.floor(total / 1440);
  if (wholeDays > 9999) return null;
  return `${two(wholeDays)}:${two(Math.floor(total / 60) % 24)}:${two(total % 60)}`;
}

// toShort turns 00:01:33 into 1h33m.
export function toShort(value: string): string {
  const [days, hours, minutes] = value.split(':').map(Number);
  const text = (days ? `${days}d` : '') + (hours ? `${hours}h` : '') + (minutes ? `${minutes}m` : '');
  return text || '0m';
}
