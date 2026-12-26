type Format = (value: number) => string;

// At most one decimal, and none if it would be 0.
const short = (value: number) => String(Math.round(value * 10) / 10);

const count: Format = (v) => {
  if (v >= 1e6) return `${short(v / 1e6)}M`;
  return v >= 1e4 ? `${short(v / 1e3)}K` : Math.round(v).toLocaleString("en");
};

const percent: Format = (v) => `${v.toFixed(v > 0 && v < 10 ? 1 : 0)}%`;

const seconds: Format = (v) => {
  if (v === 0) return "0";
  if (v < 1) return `${short(v * 1000)} ms`;
  return v < 60 ? `${short(v)} s` : `${short(v / 60)} min`;
};

const gigabytes: Format = (v) => `${(v / 1e9).toFixed(1)} GB`;

export type { Format };
export { count, gigabytes, percent, seconds };
