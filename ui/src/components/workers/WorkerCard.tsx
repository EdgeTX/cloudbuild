import { Badge, Card, Descriptions, Space, Typography } from "antd";
import { WarningOutlined } from "@ant-design/icons";
import { Job } from "@hooks/useJobsData";
import { Worker, WorkerDiagnostics } from "@hooks/useWorkersData";
import DateAgo from "@comps/DateAgo";
import JobFlags from "@comps/jobs/JobFlags";
import { formatBytes, splitName } from "./hosts";

const { Text } = Typography;

interface Props {
  worker: Worker;
  job?: Job; // that it is building
}

// What is left over from earlier builds. A running build has one of each,
// except for dangling images.
function leftovers(diag: WorkerDiagnostics): string[] {
  const found: [count: number, expected: number, name: string][] = [
    [diag.source_dirs, 1, "source folders"],
    [diag.podman_containers, 1, "containers"],
    [diag.podman_volumes, 1, "volumes"],
    [diag.podman_dangling_images, 0, "unused images"],
  ];
  return found.filter(([count, expected]) => count > expected).map(([count, , name]) => `${count} ${name}`);
}

function Diagnostics({ diag }: { diag: WorkerDiagnostics }) {
  const left = leftovers(diag);
  return (
    <>
      <Descriptions
        size="small"
        column={1}
        items={[
          {
            key: "jobs",
            label: "Builds",
            children: (
              <Space size={4} wrap>
                {diag.jobs_processed}
                <Text type="secondary">since the start</Text>
                <DateAgo date={diag.started_at} />
              </Space>
            ),
          },
          {
            key: "storage",
            label: "Own storage",
            children: (
              <Space size={4} wrap>
                {formatBytes(diag.podman_storage_bytes + diag.tmp_bytes)}
                <Text type="secondary">with {diag.podman_images} build images</Text>
              </Space>
            ),
          },
        ]}
      />
      {left.length > 0 && (
        <div>
          <WarningOutlined style={{ color: "#faad14" }} /> Left over from earlier builds: {left.join(", ")}
        </div>
      )}
      {diag.errors?.map((err) => (
        <div key={err}>
          <Text type="danger">Could not measure: {err}</Text>
        </div>
      ))}
    </>
  );
}

function WorkerCard({ worker, job }: Props) {
  return (
    <Card
      size="small"
      title={splitName(worker)[0]}
      extra={<Badge status={job ? "processing" : "default"} text={job ? "Building" : "Idle"} />}
      style={{ height: "100%" }}
    >
      {job && (
        <Space size={8} wrap style={{ marginBottom: 8 }}>
          <Text strong>{job.target}</Text>
          {job.release}
          <JobFlags flags={job.flags ?? []} />
          <Text type="secondary">started <DateAgo date={job.build_started_at} /></Text>
        </Space>
      )}
      {worker.diagnostics
        ? <Diagnostics diag={worker.diagnostics} />
        : <Text type="secondary">No diagnostics reported yet</Text>}
    </Card>
  );
}

export default WorkerCard;
