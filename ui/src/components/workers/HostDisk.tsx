import { Progress, Typography } from "antd";
import DateAgo from "@comps/DateAgo";
import { DISK_CRITICAL, DISK_WARNING, formatBytes, Host, usedPercent } from "./hosts";

const { Text } = Typography;

function HostDisk({ disk }: { disk: Host["disk"] }) {
  if (!disk) return <Text type="secondary">Disk not measured yet</Text>;
  const percent = usedPercent(disk);
  return (
    <div style={{ maxWidth: 480 }}>
      <Progress
        percent={percent}
        status={percent >= DISK_CRITICAL ? "exception" : "normal"}
        strokeColor={percent >= DISK_WARNING && percent < DISK_CRITICAL ? "#faad14" : undefined}
        format={(p) => `${p}%`}
      />
      <Text type="secondary">
        Disk: {formatBytes(disk.free)} of {formatBytes(disk.total)} free, measured{" "}
      </Text>
      <DateAgo date={disk.measured} />
    </div>
  );
}

export default HostDisk;
