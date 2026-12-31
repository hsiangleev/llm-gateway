import { ShieldCheck } from "lucide-react";
import { CopyButton } from "./ui";

export function RecoveryCodesPanel({ codes }: { codes: string[] }) {
  return (
    <div className="recovery-panel">
      <div className="recovery-head">
        <div className="recovery-icon">
          <ShieldCheck size={20} />
        </div>
        <div>
          <strong>一次性恢复码</strong>
          <p>请立即保存到安全位置。每个恢复码只能使用一次，离开此页面后无法再次查看完整内容。</p>
        </div>
      </div>
      <div className="recovery-grid">
        {codes.map((code) => (
          <code key={code}>{code}</code>
        ))}
      </div>
      <div className="recovery-actions">
        <CopyButton
          text={codes.join("\n")}
          label="复制全部恢复码"
          className="btn btn-secondary btn-sm"
          iconOnly={false}
        />
      </div>
    </div>
  );
}
