import Layout from "@comps/Layout";
import type { Decorator } from "@storybook/react-vite";

const withPage: Decorator = (Story) => (
  <Layout>
    <Story />
  </Layout>
);

export { withPage };
