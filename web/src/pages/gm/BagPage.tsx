import { BagWorkspace } from "../../components/gm/BagWorkspace";
import { useGm } from "../../components/gm/GmContext";
import { CharacterPicker } from "../../components/gm/SearchSelect";
import { Empty, PageHeader, Panel } from "../../components/ui";

export function BagPage() {
  const { bagTarget, patch } = useGm();
  return (
    <>
      <PageHeader title="背包管理" description="查看、添加和修改角色的 7 类容器。修改前请让角色下线。" />
      <Panel title="角色">
        <CharacterPicker value={bagTarget} onChange={(c) => patch({ bagTarget: c })} />
      </Panel>
      {bagTarget ? (
        <BagWorkspace key={bagTarget.cid} character={bagTarget} />
      ) : (
        <Empty title="先选择一个角色">选择后可以查看、编辑、添加、导出和导入它的容器。</Empty>
      )}
    </>
  );
}
