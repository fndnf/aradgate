import { Link } from "react-router-dom";
import { Empty, PageHeader } from "../components/ui";

export function NotFoundPage() {
  return (
    <>
      <PageHeader title="页面不存在" />
      <Empty title="这个地址没有对应的页面">
        <Link to="/">返回概览</Link>
      </Empty>
    </>
  );
}
