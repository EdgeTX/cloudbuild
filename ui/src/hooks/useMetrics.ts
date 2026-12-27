import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useContext } from "react";
import { AuthContext, AuthContextType } from "@hooks/useAuthenticated";

const REFRESH_INTERVAL = 60000;

interface Range {
  label: string;
  seconds: number;
  step: number; // seconds per point
  stepLabel: string;
}

const RANGES: Range[] = [
  { label: "1 day", seconds: 86400, step: 1800, stepLabel: "30 minutes" },
  { label: "7 days", seconds: 7 * 86400, step: 3 * 3600, stepLabel: "3 hours" },
  { label: "30 days", seconds: 30 * 86400, step: 12 * 3600, stepLabel: "12 hours" },
  { label: "90 days", seconds: 90 * 86400, step: 86400, stepLabel: "day" },
  { label: "1 year", seconds: 365 * 86400, step: 7 * 86400, stepLabel: "week" },
];

interface Sample {
  labels: Record<string, string>;
  value: number;
}

// Values by time in seconds.
type Points = Map<number, number>;

interface Result {
  metric: Record<string, string>;
  value?: [number, string];
  values?: [number, string][];
}

// Prometheus also answers with NaN, like for 0 divided by 0.
const isNumber = ([, value]: [number, string]) => Number.isFinite(+value);

async function ask(token: string, path: string, params: Record<string, string>) {
  let response: Response;
  try {
    response = await fetch(`api/metrics/${path}?${new URLSearchParams(params)}`, {
      headers: { "Authorization": `Bearer ${token}` },
    });
  } catch (err) {
    throw new Error("Oops! Could not fetch metrics", { cause: err });
  }
  if (response.status === 501) {
    throw new Error("Metrics are not set up on this server (metrics-url)");
  }
  if (!response.ok) {
    throw new Error("Oops! An error occurred while retrieving metrics");
  }
  return (await response.json()).data.result as Result[];
}

const useToken = () => (useContext(AuthContext) as AuthContextType).token;

const SMOOTH = RANGES[1]; // 3 hours

// $range and $step in a query stand for the selected period and its steps. $smooth
// is a step of at least 3 hours, for values that need some builds.
const smooth = (range: Range) => range.step < SMOOTH.step ? SMOOTH : range;
const fill = (query: string, range: Range) => query
  .replaceAll("$range", `${range.seconds}s`)
  .replaceAll("$step", `${range.step}s`)
  .replaceAll("$smooth", `${smooth(range).step}s`);
const fillLabel = (label: string, range: Range) =>
  label.replace("$step", range.stepLabel).replace("$smooth", smooth(range).stepLabel);

// Current values, one for each combination of labels.
function useMetric(query: string, range: Range) {
  const token = useToken();
  return useQuery<Sample[], Error>({
    queryKey: ["metric", { token, query, range: range.seconds }],
    refetchInterval: REFRESH_INTERVAL,
    placeholderData: keepPreviousData,
    queryFn: async () => {
      const result = await ask(token, "query", { query: fill(query, range) });
      return result.flatMap(({ metric, value }) =>
        value && isNumber(value) ? [{ labels: metric, value: +value[1] }] : []);
    },
  });
}

// Start of the data in seconds, if it doesn't cover the selected period.
// Prometheus doesn't know tfirst_over_time: there, this stays empty.
function useMetricStart(metric: string, range: Range) {
  const token = useToken();
  const { data } = useQuery<number | null, Error>({
    queryKey: ["metricStart", { token, metric, range: range.seconds }],
    refetchInterval: REFRESH_INTERVAL,
    retry: false,
    queryFn: async () => {
      // A day, as counters are missing for a while after a restart.
      const covered = await ask(token, "query", { query: fill(`count(last_over_time(${metric}[1d] offset $range))`, range) });
      if (covered.length > 0) return null;
      const [first] = await ask(token, "query", { query: fill(`min(tfirst_over_time(${metric}[$range]))`, range) });
      return first?.value && isNumber(first.value) ? +first.value[1] : null;
    },
  });
  return data ?? undefined;
}

interface History {
  times: number[];
  series: Points[]; // one for each query
}

function useMetricHistory(queries: string[], range: Range) {
  const token = useToken();
  return useQuery<History, Error>({
    queryKey: ["metricHistory", { token, queries, range: range.seconds }],
    refetchInterval: REFRESH_INTERVAL,
    placeholderData: keepPreviousData,
    queryFn: async () => {
      const end = Math.floor(Date.now() / 1000 / range.step) * range.step;
      const times: number[] = [];
      for (let t = end - range.seconds; t <= end; t += range.step) times.push(t);
      const series = await Promise.all(queries.map(async (query) => {
        const [first] = await ask(token, "query_range", {
          query: fill(query, range),
          start: String(times[0]),
          end: String(end),
          step: `${range.step}s`,
        });
        return new Map((first?.values ?? []).filter(isNumber).map(([t, v]) => [t, +v]));
      }));
      return { times, series };
    },
  });
}

export type { History, Points, Range, Sample };
export { fillLabel, RANGES, useMetric, useMetricHistory, useMetricStart };
