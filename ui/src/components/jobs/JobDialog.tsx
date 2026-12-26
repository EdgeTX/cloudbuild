import { Modal } from "antd";
import { Job } from "@hooks/useJobsData";
import JobDetail from "./JobDetail";
import JobJson from "./JobJson";
import JobLogs from "./JobLogs";

interface JobSelectionAction {
  job: Job;
  action: "detail" | "json" | "logs";
}

interface Props {
  selection?: JobSelectionAction;
  onClose: () => void;
}

function JobDialog({ selection, onClose }: Props) {
  return (
    <Modal
      open={selection !== undefined}
      onCancel={onClose}
      centered
      width={selection?.action === "logs" ? "90vw" : 800}
      footer={[]}
    >
      {selection?.action === "detail" && <JobDetail job={selection.job} />}
      {selection?.action === "json" && <JobJson job={selection.job} />}
      {selection?.action === "logs" && <JobLogs job={selection.job} />}
    </Modal>
  );
}

export type { JobSelectionAction };
export default JobDialog;
