import { count, Format } from "./format";

interface LineDef {
  title: string;
  sub: string;
  lines: [name: string, query: string][];
  format: Format;
}

// An offset like " offset 1d" is for an earlier period.
const share = (part: string, all: string, offset = "") =>
  `100 * (sum(increase(${part}[$range]${offset})) or vector(0)) / sum(increase(${all}[$range]${offset}))`;

const quantile = (q: number, metric: string, period = "$step", offset = "") =>
  `histogram_quantile(${q}, sum(increase(${metric}[${period}]${offset})) by (le))`;

// Number of builds that started more than the given time after their request.
// A free worker starts them at once. The time must be a limit in artifactory/metrics.go.
const waited = (seconds: number, period = "$step", offset = "") =>
  `sum(increase(build_wait_seconds_count[${period}]${offset})) - `
  + `sum(increase(build_wait_seconds_bucket{le="${seconds}"}[${period}]${offset}))`;

const REQUESTS: LineDef = {
  title: "Requests and downloads",
  sub: "per $step",
  lines: [
    ["Requests", "sum(increase(build_request_total[$step]))"],
    ["Downloads", "sum(increase(firmware_delivered_total[$step]))"],
  ],
  format: count,
};

export type { LineDef };
export { quantile, REQUESTS, share, waited };
