import { ReactNode } from "react";
import { Card, Col, Row, Typography } from "antd";
import { WarningOutlined } from "@ant-design/icons";
import { Link } from "react-router-dom";
import Layout from "@comps/Layout";
import ServerErrors from "@comps/jobs/ServerErrors";
import { count, Format, gigabytes, percent, seconds } from "@comps/metrics/format";
import { Lines } from "@comps/metrics/Panel";
import { quantile, REQUESTS, share } from "@comps/metrics/queries";
import { useJobsData } from "@hooks/useJobsData";
import { RANGES, useMetric } from "@hooks/useMetrics";
import { useWorkersData } from "@hooks/useWorkersData";
import "@comps/metrics/metrics.css";

const [DAY, WEEK] = RANGES;

interface Trend {
  title: string;
  query: (offset: string) => string; // of one day
  counter: string; // tells whether there is data for the day before
  format: Format;
}

const sum = (metric: string) => (offset: string) => `sum(increase(${metric}[$range]${offset}))`;

const TRENDS: Trend[] = [
  { title: "Requests", query: sum("build_request_total"), counter: "build_request_total", format: count },
  { title: "Downloads", query: sum("firmware_delivered_total"), counter: "firmware_delivered_total", format: count },
  {
    title: "Users",
    query: (offset) => `max(build_request_sources{window="24h"}${offset})`,
    counter: "build_request_sources",
    format: count,
  },
  {
    title: "Failed builds",
    query: (offset) => share('build_result_total{result!="success"}', "build_result_total", offset),
    counter: "build_result_total",
    format: percent,
  },
  {
    title: "Typical waiting time",
    query: (offset) => quantile(0.5, "build_wait_seconds_bucket", "$range", offset),
    counter: "build_wait_seconds_count",
    format: seconds,
  },
];

function Tile({ title, value, children }: { title: ReactNode; value: ReactNode; children?: ReactNode }) {
  return (
    <Card size="small" style={{ height: "100%" }}>
      <div className="metrics-muted">{title}</div>
      <div className="metrics-value">{value}</div>
      <div className="metrics-muted">{children}</div>
    </Card>
  );
}

const Warning = ({ children }: { children: ReactNode }) => (
  <><WarningOutlined style={{ color: "#faad14" }} /> {children}</>
);

function TrendTile({ title, query, counter, format }: Trend) {
  const now = useMetric(query(""), DAY).data;
  const before = useMetric(`(${query(" offset 1d")}) and on() count(${counter} offset 2d)`, DAY).data;
  return (
    <Tile title={title} value={now?.length ? format(now[0].value) : "–"}>
      {before?.length ? `Day before: ${format(before[0].value)}` : "Day before: no data"}
    </Tile>
  );
}

// Filesystems on real disks, as reported by Prometheus' node exporter. The boot
// partitions are left out.
const disks = (metric: string) => `node_filesystem_${metric}_bytes{fstype=~"ext4|xfs|btrfs|zfs"}`;
const DISK_USED = `(${disks("size")} - ${disks("free")})`;
const DISK_WARNING = 75; // percent

// Free space of each disk, or nothing if the metrics don't contain it.
function useDisks() {
  const free = useMetric(disks("avail"), DAY);
  const used = useMetric(`100 * ${DISK_USED} / (${DISK_USED} + ${disks("avail")})`, DAY);
  if (free.error || used.error) return [];

  const found = new Map<string, { name: string; free: number; used: number }>();
  const key = (labels: Record<string, string>) => `${labels.instance} ${labels.device}`;
  // A disk can be mounted several times. The shortest path is the main one.
  const byPath = (free.data ?? []).toSorted((a, b) => a.labels.mountpoint.length - b.labels.mountpoint.length);
  for (const { labels, value } of byPath) {
    const usage = used.data?.find((other) => key(other.labels) === key(labels));
    if (usage && !found.has(key(labels))) {
      found.set(key(labels), { name: `${labels.instance}: ${labels.mountpoint}`, free: value, used: usage.value });
    }
  }
  return [...found.values()];
}

function Now() {
  const workers = useWorkersData().data;
  const building = useJobsData("building", 0, 10, {}).data?.total_rows;
  const waiting = useJobsData("queued", 0, 10, {}).data?.total_rows;
  const disks = useDisks();

  const tiles = [
    <Tile title={<Link to="/workers">Workers online</Link>} value={workers?.length ?? "–"}>
      {workers?.length === 0 && <Warning>Nothing can be built</Warning>}
    </Tile>,
    <Tile title={<Link to="/jobs">Builds running</Link>} value={building ?? "–"} />,
    <Tile title={<Link to="/jobs">Builds waiting</Link>} value={waiting ?? "–"} />,
    ...disks.map(({ name, free, used }) => (
      <Tile title={`Free on ${name}`} value={gigabytes(free)}>
        {used >= DISK_WARNING ? <Warning>{percent(used)} used</Warning> : `${percent(used)} used`}
      </Tile>
    )),
  ];
  return tiles.map((tile, i) => <Col key={i} xs={12} md={8} xl={{ flex: "20%" }}>{tile}</Col>);
}

function Section({ children }: { children: ReactNode }) {
  return (
    <Col span={24}>
      <Typography.Title level={5} style={{ margin: "8px 0 0" }}>{children}</Typography.Title>
    </Col>
  );
}

function Home() {
  return (
    <Layout>
      <div className="metrics">
        <Row gutter={[12, 12]}>
          <Section>Now</Section>
          <Now />
          <Section>Last 24 hours</Section>
          {TRENDS.map((trend) => (
            <Col key={trend.title} xs={12} md={8} xl={{ flex: "20%" }}>
              <TrendTile {...trend} />
            </Col>
          ))}
          <Section>Last 7 days</Section>
          <Col xs={24} xl={12}><Lines {...REQUESTS} range={WEEK} /></Col>
          <Col xs={24} xl={12}><ServerErrors /></Col>
        </Row>
      </div>
    </Layout>
  );
}

export default Home;
