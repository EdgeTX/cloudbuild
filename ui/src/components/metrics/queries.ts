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
export { quantile, REQUESTS, share };
