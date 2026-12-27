import { useState } from "react";
import { Card, Col, Row, Segmented } from "antd";
import Layout from "@comps/Layout";
import BarChart from "@comps/metrics/BarChart";
import { count, Format, gigabytes, percent, seconds } from "@comps/metrics/format";
import { Lines, Panel } from "@comps/metrics/Panel";
import { LineDef, perStep, quantile, REQUESTS, share, waited } from "@comps/metrics/queries";
import { ERROR_NAMES } from "@comps/jobs/errorNames";
import { Range, RANGES, useMetric, useMetricStart } from "@hooks/useMetrics";
import "@comps/metrics/metrics.css";

const MAX_BARS = 10;

interface TileDef {
  title: string;
  query: string;
  format: Format;
  counter?: string; // where the numbers of the selected period come from
}

interface BarDef {
  title: string;
  unit: string;
  metric: string;
  label: string;
  counter?: string; // shows since when we count, if the metric itself only appears later
  names?: (value: string) => string;
}

const TILES: TileDef[] = [
  { title: "Downloads", query: "sum(increase(firmware_delivered_total[$range]))", format: count, counter: "firmware_delivered_total" },
  { title: "Requests", query: "sum(increase(build_request_total[$range]))", format: count, counter: "build_request_total" },
  {
    title: "Already built",
    query: share('build_request_total{outcome="ready"}', 'build_request_total{outcome!=""}'),
    format: percent,
    counter: 'build_request_total{outcome!=""}',
  },
  {
    title: "Failed builds",
    query: share('build_result_total{result!="success"}', "build_result_total"),
    format: percent,
    counter: "build_result_total",
  },
  { title: "Users in 30 days", query: 'max(build_request_sources{window="30d"})', format: count },
  { title: "Firmware stored", query: "max(firmware_bytes)", format: gigabytes },
];

const LINES: LineDef[] = [
  REQUESTS,
  {
    title: "Users",
    sub: "different addresses, estimated",
    lines: [
      ["Last 30 days", 'max(build_request_sources{window="30d"})'],
      ["Last 7 days", 'max(build_request_sources{window="7d"})'],
      ["Last 24 hours", 'max(build_request_sources{window="24h"})'],
    ],
    format: count,
  },
  {
    title: "Builds",
    sub: "per $step",
    lines: [
      ["Successful", perStep('build_result_total{result="success"}')],
      ["Failed", perStep('build_result_total{result!="success"}')],
    ],
    format: count,
  },
  {
    title: "Build time",
    sub: "of successful builds, per $smooth",
    lines: [
      ["Median", quantile(0.5, "build_duration_seconds_bucket", "$smooth")],
      ["Slowest 5%", quantile(0.95, "build_duration_seconds_bucket", "$smooth")],
    ],
    format: seconds,
  },
  {
    title: "Busiest moment",
    sub: "builds at the same time, per $step",
    lines: [
      ["Running", "max(max_over_time(build_request_building[$step]))"],
      ["Waiting", "max(max_over_time(build_request_queued[$step]))"],
    ],
    format: count,
  },
  {
    title: "Builds that had to wait",
    sub: "for a free worker, per $step",
    lines: [
      ["More than 5 s", waited(5)],
      ["More than 1 min", waited(60)],
      ["More than 5 min", waited(300)],
    ],
    format: count,
  },
  {
    title: "Answer time",
    sub: "of the API for firmware requests",
    lines: [
      ["Median", quantile(0.5, 'http_request_duration_seconds_bucket{route="POST /api/jobs"}')],
      ["Slowest 1%", quantile(0.99, 'http_request_duration_seconds_bucket{route="POST /api/jobs"}')],
    ],
    format: seconds,
  },
];

const names = (map: Record<string, string>) => (value: string) => map[value] ?? value;

const countries = new Intl.DisplayNames("en", { type: "region", fallback: "code" });

const BARS: BarDef[] = [
  { title: "Releases", unit: "Requests", metric: "build_request_total", label: "release" },
  { title: "Radios", unit: "Requests", metric: "build_request_total", label: "target" },
  {
    title: "Languages",
    unit: "Requests",
    metric: 'build_request_option_total{option="language"}',
    label: "value",
  },
  {
    title: "Countries",
    unit: "Requests",
    metric: "build_request_country_total",
    label: "country",
    names: (code) => code === "T1" ? "Tor" : code === "XX" || code === "unknown" ? "Unknown" : countries.of(code) ?? code,
  },
  {
    title: "Outcome of requests",
    unit: "Requests",
    metric: 'build_request_total{outcome!=""}',
    label: "outcome",
    names: names({
      ready: "Already built",
      new: "New build",
      pending: "Build under way",
      retry: "Built again after error",
      failed: "Failed before",
    }),
  },
  {
    title: "Reasons for failed builds",
    unit: "Builds",
    metric: 'build_result_total{result!="success"}',
    counter: "build_result_total",
    label: "result",
    names: names(ERROR_NAMES),
  },
  {
    title: "Clients",
    unit: "Requests",
    metric: "build_request_client_total",
    label: "client",
    names: names({
      buddy: "Buddy on the web",
      buddy_app: "Buddy app",
      companion: "Companion",
      browser: "Other websites",
      other: "Other programs",
    }),
  },
  {
    title: "Operating systems",
    unit: "Requests",
    metric: "build_request_os_total",
    label: "os",
    names: names({
      windows: "Windows",
      macos: "macOS",
      linux: "Linux",
      android: "Android",
      ios: "iOS",
      chromeos: "ChromeOS",
      unknown: "Unknown",
    }),
  },
  {
    title: "Rejected requests",
    unit: "Requests",
    metric: "build_request_rejected_total",
    counter: "build_request_client_total",
    label: "reason",
    names: names({
      release: "Unknown release",
      target: "Unsupported radio",
      option: "Unknown option",
      option_in_release: "Option not in release",
      invalid: "Invalid request",
    }),
  },
];

interface Props {
  range: Range;
}

// Like ", 7 days", or " since 25 Dec" if there is no older data.
function Period({ counter, range }: { counter: string } & Props) {
  const start = useMetricStart(counter, range);
  if (!start) return `, ${range.label}`;
  const time = range.seconds <= 86400 ? { hour: "2-digit", minute: "2-digit" } as const : {};
  return ` since ${new Date(start * 1000).toLocaleString("en-GB", { day: "numeric", month: "short", ...time })}`;
}

function Tile({ title, query, format, counter, range }: TileDef & Props) {
  const { data } = useMetric(query, range);
  return (
    <Card size="small">
      <div className="metrics-muted">{title}{counter && <Period counter={counter} range={range} />}</div>
      <div className="metrics-value">{data?.length ? format(data[0].value) : "–"}</div>
    </Card>
  );
}

function Bars({ title, unit, metric, label, counter = metric, names, range }: BarDef & Props) {
  const { data, error, isLoading } = useMetric(`sum(increase(${metric}[$range])) by (${label})`, range);
  const all = (data ?? [])
    .map(({ labels, value }) => ({ name: labels[label] ?? "Unknown", value: Math.round(value) }))
    .filter(({ value }) => value > 0)
    .sort((a, b) => b.value - a.value);
  const bars = all.slice(0, MAX_BARS).map(({ name, value }) => ({ name: names ? names(name) : name, value }));
  return (
    <Panel
      title={title}
      sub={
        <>
          {unit.toLowerCase()}
          <Period counter={counter} range={range} />
          {all.length > MAX_BARS && `, top ${MAX_BARS} of ${all.length}`}
        </>
      }
      error={error}
      loading={isLoading}
      empty={bars.length === 0}
    >
      {() => (
        <BarChart title={title} unit={unit} bars={bars} total={all.reduce((sum, { value }) => sum + value, 0)} />
      )}
    </Panel>
  );
}

function Metrics() {
  const [range, setRange] = useState(RANGES[1]);
  return (
    <Layout>
      <div className="metrics">
        <Segmented
          options={RANGES.map(({ label }) => label)}
          value={range.label}
          onChange={(label) => setRange(RANGES.find((r) => r.label === label) ?? range)}
          style={{ marginBottom: 12 }}
        />
        <Row gutter={[12, 12]}>
          {TILES.map((tile) => (
            <Col key={tile.title} xs={12} md={8} xl={4}>
              <Tile {...tile} range={range} />
            </Col>
          ))}
          {LINES.map((def) => (
            <Col key={def.title} xs={24} lg={12} xxl={8}>
              <Lines {...def} range={range} />
            </Col>
          ))}
          {BARS.map((def) => (
            <Col key={def.title} xs={24} lg={12} xxl={8}>
              <Bars {...def} range={range} />
            </Col>
          ))}
        </Row>
      </div>
    </Layout>
  );
}

export default Metrics;
