import { useState } from "react";
import { Alert, Button, Card, Skeleton, Space, Typography } from "antd";
import { CheckCircleOutlined, WarningOutlined } from "@ant-design/icons";
import dayjs from "dayjs";
import DateAgo from "@comps/DateAgo";
import { useJobsData } from "@hooks/useJobsData";
import { ERROR_NAMES } from "./errorNames";
import JobDialog, { JobSelectionAction } from "./JobDialog";
import JobFlags from "./JobFlags";

const { Text } = Typography;

const DAYS = 7;
const MAX_ROWS = 5;

// The latest builds that failed because of a problem on the server. They
// disappear as soon as they are built again.
function ServerErrors() {
  const { data, error } = useJobsData("server-error", 0, 50, {
    sortData: { sort: "build_ended_at", sort_desc: "true" },
  });
  const [selected, setSelected] = useState<JobSelectionAction>();

  const since = dayjs().subtract(DAYS, "day");
  const jobs = (data?.rows ?? []).filter((job) => dayjs(job.build_ended_at).isAfter(since));
  return (
    <Card size="small" title="Needs attention" style={{ height: "100%" }}>
      <div className="metrics-legend">
        builds of the last {DAYS} days that failed because of a problem on the server
        {jobs.length > MAX_ROWS && `, latest ${MAX_ROWS} of ${jobs.length}`}
      </div>
      {error && <Alert type="error" title={error.message} />}
      {!error && !data && <Skeleton active />}
      {data && jobs.length === 0 && (
        <Text><CheckCircleOutlined style={{ color: "#52c41a" }} /> None</Text>
      )}
      {jobs.slice(0, MAX_ROWS).map((job) => (
        <div key={job.id} className="metrics-row">
          <Space size={8} wrap>
            <WarningOutlined style={{ color: "#faad14" }} />
            <Text strong>{ERROR_NAMES[job.error_type ?? ""] ?? job.error_type}</Text>
            {job.target}
            {job.release}
            <JobFlags flags={job.flags ?? []} />
            <DateAgo date={job.build_ended_at} />
          </Space>
          <Button type="link" size="small" onClick={() => setSelected({ job, action: "logs" })}>Log</Button>
        </div>
      ))}
      <JobDialog selection={selected} onClose={() => setSelected(undefined)} />
    </Card>
  );
}

export default ServerErrors;
