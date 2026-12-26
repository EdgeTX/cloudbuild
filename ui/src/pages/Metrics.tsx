import { ReactNode, useState } from "react";
import { Alert, Card, Col, Empty, Row, Segmented, Skeleton } from "antd";
import Layout from "@comps/Layout";
import BarChart from "@comps/metrics/BarChart";
import { count, Format, gigabytes, percent, seconds } from "@comps/metrics/format";
import LineChart from "@comps/metrics/LineChart";
import { Range, RANGES, useMetric, useMetricHistory, useMetricStart } from "@hooks/useMetrics";
import "@comps/metrics/metrics.css";

const MAX_BARS = 10;

interface TileDef {
  title: string;
  query: string;
  format: Format;
  counter?: string; // where the numbers of the selected period come from
}

interface LineDef {
  title: string;
  sub: string;
  lines: [name: string, query: string][];
  format: Format;
}

interface BarDef {
  title: string;
  unit: string;
  metric: string;
  label: string;
  counter?: string; // shows since when we count, if the metric itself only appears later
  names?: (value: string) => string;
}

const share = (part: string, all: string) =>
  `100 * (sum(increase(${part}[$range])) or vector(0)) / sum(increase(${all}[$range]))`;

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

const quantile = (q: number, metric: string) =>
  `histogram_quantile(${q}, sum(increase(${metric}[$step])) by (le))`;

const LINES: LineDef[] = [
  {
    title: "Requests and downloads",
    sub: "per $step",
    lines: [
      ["Requests", "sum(increase(build_request_total[$step]))"],
      ["Downloads", "sum(increase(firmware_delivered_total[$step]))"],
    ],
    format: count,
  },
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
      ["Successful", 'sum(increase(build_result_total{result="success"}[$step]))'],
      ["Failed", 'sum(increase(build_result_total{result!="success"}[$step]))'],
    ],
    format: count,
  },
  {
    title: "Build time",
    sub: "of successful builds",
    lines: [
      ["Median", quantile(0.5, "build_duration_seconds_bucket")],
      ["Slowest 5%", quantile(0.95, "build_duration_seconds_bucket")],
    ],
    format: seconds,
  },
  {
    title: "Waiting time",
    sub: "until a build starts",
    lines: [
      ["Median", quantile(0.5, "build_wait_seconds_bucket")],
      ["Slowest 5%", quantile(0.95, "build_wait_seconds_bucket")],
    ],
    format: seconds,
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
    names: names({
      too_big: "Too big for the radio",
      compile_error: "Doesn't compile",
      link_error: "Doesn't link",
      timeout: "Took too long",
      source_missing: "Source not found",
      download: "Download failed",
      disk_full: "Disk full",
      out_of_memory: "Out of memory",
      storage: "Storing failed",
      internal: "Internal error",
      other: "Other",
    }),
  },
  {
    title: "Clients",
    unit: "Requests",
    metric: "build_request_client_total",
    label: "client",
    names: names({ buddy: "EdgeTX Buddy", companion: "EdgeTX Companion", browser: "Other websites", other: "Other programs" }),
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

interface PanelProps {
  title: string;
  sub: ReactNode;
  legend?: string[];
  error: Error | null;
  loading: boolean;
  empty: boolean;
  children: () => ReactNode;
}

function Panel({ title, sub, legend = [], error, loading, empty, children }: PanelProps) {
  let body: ReactNode;
  if (error) {
    body = <Alert type="error" title={error.message} />;
  } else if (loading) {
    body = <Skeleton active />;
  } else if (empty) {
    body = <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No data in this period" />;
  } else {
    body = children();
  }
  return (
    <Card size="small" title={title} style={{ height: "100%" }}>
      <div className="metrics-legend">
        <span>{sub}</span>
        {legend.map((name, i) => (
          <span key={name}>
            <span className="metrics-key" style={{ background: `var(--metrics-${i + 1})` }} />
            {name}
          </span>
        ))}
      </div>
      {body}
    </Card>
  );
}

function Lines({ title, sub, lines, format, range }: LineDef & Props) {
  const { data, error, isLoading } = useMetricHistory(lines.map(([, query]) => query), range);
  const legend = lines.map(([name]) => name);
  return (
    <Panel
      title={title}
      sub={sub.replace("$step", range.stepLabel)}
      legend={legend}
      error={error}
      loading={isLoading}
      empty={!data?.series.some((points) => points.size > 0)}
    >
      {() => data && <LineChart title={title} names={legend} history={data} format={format} />}
    </Panel>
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
