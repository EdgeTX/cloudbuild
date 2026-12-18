import { JobCreationStatus } from "@hooks/useCreateJobs";
import { Empty, Row, Spin, theme } from "antd";
import JobCreateStatus from "./JobCreateStatus";

interface Props {
  jobsStatus: JobCreationStatus[];
  isLoading: boolean;
}

function JobCreateOutput({ jobsStatus, isLoading }: Props) {
  const { token } = theme.useToken();

  if (jobsStatus.length === 0) {
    return (
      <Row style={{ height: "100%" }} align={"middle"} justify={"center"}>
        {!isLoading && <Empty />}
        {isLoading && <Spin size="large" />}
      </Row>
    );
  }

  const divider =
    `${token.lineWidth}px ${token.lineType} ${token.colorSplit}`;

  return (
    <div>
      {jobsStatus.map((jobStatus, index) => (
        <div
          // Results have no stable id and the list is replaced as a whole.
          key={index}
          style={{
            padding: `${token.paddingSM}px 0`,
            borderBottom: index < jobsStatus.length - 1 ? divider : undefined,
          }}
        >
          <JobCreateStatus {...{ jobStatus }} />
        </div>
      ))}
    </div>
  );
}

export default JobCreateOutput;
