import Layout from "@comps/Layout";
import { Col, Empty, Result, Row, Spin } from "antd";
import { useJobsData } from "@hooks/useJobsData";
import { useWorkersData } from "@hooks/useWorkersData";
import WorkerCard from "@comps/workers/WorkerCard";

function Workers() {
  const { isLoading, error, data } = useWorkersData();
  const building = useJobsData("building", 0, 50, {}).data?.rows ?? [];

  if (isLoading) {
    return (
      <Layout>
        <Row justify={"center"} align={"middle"} style={{ height: "100%" }}>
          <Spin size="large" />
        </Row>
      </Layout>
    );
  }

  if (error) {
    return (
      <Layout>
        <Result status="error" title={error.message} />
      </Layout>
    );
  }

  return (
    <Layout>
      {data?.length === 0 && <Empty description="No worker is online" />}
      <Row gutter={[12, 12]}>
        {data?.map((worker) => (
          <Col key={worker.id} xs={24} md={12} xxl={6}>
            <WorkerCard worker={worker} job={building.find((job) => job.worker === worker.hostname)} />
          </Col>
        ))}
      </Row>
    </Layout>
  );
}

export default Workers;
