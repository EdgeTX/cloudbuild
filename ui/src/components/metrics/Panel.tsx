import { ReactNode } from "react";
import { Alert, Card, Empty, Skeleton } from "antd";
import { Range, useMetricHistory } from "@hooks/useMetrics";
import LineChart from "./LineChart";
import { LineDef } from "./queries";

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

function Lines({ title, sub, lines, format, range }: LineDef & { range: Range }) {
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

export { Lines, Panel };
