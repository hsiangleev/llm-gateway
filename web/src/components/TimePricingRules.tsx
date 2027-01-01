import { useEffect, useState, type FormEvent } from "react";
import { Clock, Loader2, Pencil, Plus, Trash2 } from "lucide-react";
import { api, type PricingTimeRule } from "../api";
import { ConfirmDialog, Modal } from "./Modal";
import { EmptyState, LoadingBlock, Toggle } from "./ui";
import { errorMessage } from "../utils";
import { useToast } from "../toast";

interface RuleForm {
  name: string;
  model: string;
  weekdays: number;
  start: string;
  end: string;
  allDay: boolean;
  holiday: boolean;
  excludeAdjusted: boolean;
  startDate: string;
  endDate: string;
  multiplier: string;
  enabled: boolean;
}

const emptyForm: RuleForm = {
  name: "",
  model: "",
  weekdays: 127,
  start: "00:30",
  end: "08:30",
  allDay: false,
  holiday: false,
  excludeAdjusted: false,
  startDate: "",
  endDate: "",
  multiplier: "0.5",
  enabled: true,
};

const baseWeekdayOptions = [
  { value: 127, label: "每天" },
  { value: 62, label: "工作日（不含法定节假日）" },
  { value: 65, label: "周末（周六、周日）" },
];

const dayLabels = ["日", "一", "二", "三", "四", "五", "六"];

function minutesToTime(minutes: number): string {
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;
}

function timeToMinutes(value: string): number | null {
  const match = /^(\d{2}):(\d{2})$/.exec(value);
  if (!match) return null;
  const h = Number(match[1]);
  const m = Number(match[2]);
  if (h < 0 || h > 23 || m < 0 || m > 59) return null;
  return h * 60 + m;
}

function weekdaysLabel(mask: number): string {
  if (mask === 127) return "每天";
  if (mask === 62) return "工作日";
  if (mask === 65) return "周末";
  return dayLabels.filter((_, index) => mask & (1 << index)).map((label) => `周${label}`).join("、") || "—";
}

function ruleToForm(rule: PricingTimeRule): RuleForm {
  return {
    name: rule.name,
    model: rule.model,
    weekdays: rule.weekdays,
    start: minutesToTime(rule.start_minute),
    end: minutesToTime(rule.end_minute),
    allDay: rule.all_day ?? false,
    holiday: rule.holiday ?? false,
    excludeAdjusted: rule.exclude_adjusted ?? false,
    startDate: rule.start_date ?? "",
    endDate: rule.end_date ?? "",
    multiplier: String(rule.multiplier),
    enabled: rule.enabled,
  };
}

export function TimePricingRules() {
  const toast = useToast();
  const [rules, setRules] = useState<PricingTimeRule[]>([]);
  const [timezone, setTimezone] = useState("Asia/Shanghai");
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [formMode, setFormMode] = useState<"create" | "edit" | null>(null);
  const [editing, setEditing] = useState<PricingTimeRule | null>(null);
  const [form, setForm] = useState<RuleForm>(emptyForm);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [togglingId, setTogglingId] = useState<number | null>(null);
  const [deleting, setDeleting] = useState<PricingTimeRule | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const load = async () => {
    setLoading(true);
    setLoadError("");
    try {
      const data = await api.get<{ items: PricingTimeRule[]; timezone: string }>("/api/pricing/time-rules");
      setRules(data.items ?? []);
      if (data.timezone) setTimezone(data.timezone);
    } catch (err) {
      setLoadError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const openCreate = () => {
    setEditing(null);
    setForm(emptyForm);
    setFormError("");
    setFormMode("create");
  };

  const openEdit = (rule: PricingTimeRule) => {
    setEditing(rule);
    setForm(ruleToForm(rule));
    setFormError("");
    setFormMode("edit");
  };

  const closeForm = () => {
    if (saving) return;
    setFormMode(null);
    setEditing(null);
    setFormError("");
  };

  const submitForm = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    const model = form.model.trim();
    if (!model) {
      setFormError("请输入模型名称");
      return;
    }
    const startMinute = form.allDay ? 0 : timeToMinutes(form.start);
    const endMinute = form.allDay ? 0 : timeToMinutes(form.end);
    if (!form.allDay && (startMinute === null || endMinute === null)) {
      setFormError("请输入有效的开始和结束时间");
      return;
    }
    if (!form.allDay && startMinute === endMinute) {
      setFormError("开始时间和结束时间不能相同");
      return;
    }
    const startDate = form.holiday ? "" : form.startDate.trim();
    const endDate = form.holiday ? "" : form.endDate.trim();
    if (!form.holiday) {
      if ((startDate === "") !== (endDate === "")) {
        setFormError("开始日期和结束日期需同时填写");
        return;
      }
      if (startDate && endDate && startDate > endDate) {
        setFormError("开始日期不能晚于结束日期");
        return;
      }
    }
    const multiplier = Number(form.multiplier);
    if (!Number.isFinite(multiplier) || multiplier <= 0 || multiplier > 100) {
      setFormError("倍率必须大于 0 且不超过 100");
      return;
    }
    setSaving(true);
    setFormError("");
    const payload = {
      name: form.name.trim(),
      model,
      weekdays: form.holiday ? 127 : form.weekdays,
      start_minute: startMinute ?? 0,
      end_minute: endMinute ?? 0,
      all_day: form.allDay,
      holiday: form.holiday,
      exclude_adjusted: form.excludeAdjusted,
      start_date: startDate,
      end_date: endDate,
      multiplier,
      enabled: form.enabled,
    };
    try {
      if (formMode === "create") {
        const result = await api.post<{ rule: PricingTimeRule }>("/api/pricing/time-rules", payload);
        setRules((current) => [...current, result.rule].sort((a, b) => a.model.localeCompare(b.model) || a.id - b.id));
        toast.success("分时规则已创建");
      } else if (editing) {
        const result = await api.patch<{ rule: PricingTimeRule }>(`/api/pricing/time-rules/${editing.id}`, payload);
        setRules((current) =>
          current
            .map((item) => (item.id === editing.id ? result.rule : item))
            .sort((a, b) => a.model.localeCompare(b.model) || a.id - b.id),
        );
        toast.success("分时规则已保存");
      }
      setFormMode(null);
      setEditing(null);
    } catch (err) {
      setFormError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (rule: PricingTimeRule, next: boolean) => {
    setTogglingId(rule.id);
    try {
      const result = await api.patch<{ rule: PricingTimeRule }>(`/api/pricing/time-rules/${rule.id}`, {
        name: rule.name,
        model: rule.model,
        weekdays: rule.weekdays,
        start_minute: rule.start_minute,
        end_minute: rule.end_minute,
        all_day: rule.all_day ?? false,
        holiday: rule.holiday ?? false,
        exclude_adjusted: rule.exclude_adjusted ?? false,
        start_date: rule.start_date ?? "",
        end_date: rule.end_date ?? "",
        multiplier: rule.multiplier,
        enabled: next,
      });
      setRules((current) => current.map((item) => (item.id === rule.id ? result.rule : item)));
      toast.success(next ? "分时规则已启用" : "分时规则已停用");
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setTogglingId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleting || deleteBusy) return;
    setDeleteBusy(true);
    try {
      await api.delete(`/api/pricing/time-rules/${deleting.id}`);
      setRules((current) => current.filter((item) => item.id !== deleting.id));
      toast.success("分时规则已删除");
      setDeleting(null);
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setDeleteBusy(false);
    }
  };

  const weekdayOptions: { value: string; label: string }[] = [
    ...baseWeekdayOptions.map((option) => ({ value: String(option.value), label: option.label })),
    { value: "holiday", label: "法定节假日（中国）" },
  ];
  if (!form.holiday && !baseWeekdayOptions.some((option) => option.value === form.weekdays)) {
    weekdayOptions.push({ value: String(form.weekdays), label: `自定义（${weekdaysLabel(form.weekdays)}）` });
  }

  return (
    <section className="panel pricing-time-panel">
      <div className="panel-head">
        <div className="panel-title-wrap">
          <span className="panel-icon"><Clock size={18} /></span>
          <div>
            <div className="panel-title">分时价格规则</div>
            <div className="panel-subtitle">为特定模型设置时间段和计费倍率，例如 DeepSeek 闲时折扣</div>
          </div>
        </div>
        <button type="button" className="btn btn-primary btn-sm" onClick={openCreate}>
          <Plus size={15} /> 添加分时规则
        </button>
      </div>
      <div className="pricing-hint">
        按请求开始时间在网关时区（{timezone}）匹配；导入的历史用量按小时桶中点估算。可同时配置夜间循环规则、周末规则、法定节假日规则和指定日期规则：
        指定日期规则优先于法定节假日规则，法定节假日规则优先于工作日/周末/每天规则，更具体的星期规则（如周末）优先于每天规则；相同日期范围和星期的规则时间段不能重叠。
        「工作日」不含法定节假日，但调休上班日算工作日；「周末」也不含法定节假日，调休上班日不算周末。法定节假日使用内置中国节假日日历（2025–2027）。倍率 1 表示原价。
      </div>

      {loadError && (
        <div className="notice notice-danger inline-error">
          <span>{loadError}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load()}>重试</button>
        </div>
      )}

      {loading && rules.length === 0 ? (
        <LoadingBlock label="正在读取分时规则…" />
      ) : rules.length === 0 ? (
        <EmptyState
          icon={<Clock size={24} />}
          title="还没有分时规则"
          description="添加一条规则，在指定时间段内按倍率调整模型费用估算。"
          action={
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              <Plus size={16} /> 添加分时规则
            </button>
          }
        />
      ) : (
        <div className="table-wrap">
          <table className="data-table compact time-rules-table">
            <thead>
              <tr>
                <th>名称</th>
                <th>模型</th>
                <th>生效日期</th>
                <th>时间段</th>
                <th className="num">倍率</th>
                <th>启用</th>
                <th className="actions-col">操作</th>
              </tr>
            </thead>
            <tbody>
              {rules.map((rule) => (
                <tr key={rule.id}>
                  <td>{rule.name || <span className="muted">未命名</span>}</td>
                  <td><code className="mono">{rule.model}</code></td>
                  <td>
                    {rule.holiday ? "法定节假日" : weekdaysLabel(rule.weekdays)}
                    {rule.holiday && <div className="cell-sub">调休上班按工作日</div>}
                    {!rule.holiday && rule.exclude_adjusted && <div className="cell-sub">调休上班按原星期</div>}
                    {!rule.holiday && (rule.start_date || rule.end_date) && (
                      <div className="cell-sub">{rule.start_date} ~ {rule.end_date}</div>
                    )}
                  </td>
                  <td className="mono">
                    {rule.all_day ? "全天" : `${minutesToTime(rule.start_minute)}–${minutesToTime(rule.end_minute)}`}
                    {!rule.all_day && rule.start_minute > rule.end_minute && <span className="cell-sub"> 跨午夜</span>}
                  </td>
                  <td className="num">× {rule.multiplier}</td>
                  <td>
                    <div className="toggle-cell">
                      <Toggle
                        checked={rule.enabled}
                        label={`${rule.enabled ? "停用" : "启用"}分时规则 ${rule.name || rule.model}`}
                        disabled={togglingId === rule.id}
                        onChange={(next) => void toggleEnabled(rule, next)}
                      />
                      <span className={rule.enabled ? "status-text enabled" : "status-text"}>{rule.enabled ? "启用" : "停用"}</span>
                    </div>
                  </td>
                  <td className="actions-cell">
                    <button type="button" className="btn btn-ghost btn-sm" onClick={() => openEdit(rule)}>
                      <Pencil size={15} /> 编辑
                    </button>
                    <button type="button" className="btn btn-ghost btn-sm danger-text" onClick={() => setDeleting(rule)}>
                      <Trash2 size={15} /> 删除
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {formMode && (
        <Modal
          title={formMode === "create" ? "添加分时规则" : "编辑分时规则"}
          onClose={closeForm}
          size="lg"
          closeOnBackdrop={!saving}
          footer={
            <>
              <button type="button" className="btn btn-secondary" onClick={closeForm} disabled={saving}>
                取消
              </button>
              <button type="submit" form="time-rule-form" className="btn btn-primary" disabled={saving}>
                {saving && <Loader2 size={16} className="spin" />}
                {formMode === "create" ? "创建规则" : "保存"}
              </button>
            </>
          }
        >
          <form id="time-rule-form" className="form-stack" onSubmit={submitForm}>
            <div className="form-grid two">
              <label className="field">
                <span>规则名称</span>
                <input
                  className="text-input"
                  value={form.name}
                  onChange={(event) => setForm({ ...form, name: event.target.value })}
                  placeholder="例如 DeepSeek 闲时"
                  maxLength={80}
                  autoFocus
                />
              </label>
              <label className="field">
                <span>模型</span>
                <input
                  className="text-input mono"
                  value={form.model}
                  onChange={(event) => setForm({ ...form, model: event.target.value })}
                  placeholder="例如 deepseek-chat"
                  spellCheck={false}
                />
              </label>
            </div>
            <div className="form-grid two">
              <label className="field">
                <span>生效日期</span>
                <select
                  className="text-input select-input"
                  value={form.holiday ? "holiday" : String(form.weekdays)}
                  onChange={(event) => {
                    const value = event.target.value;
                    if (value === "holiday") {
                      setForm({ ...form, holiday: true, weekdays: 127, allDay: true, startDate: "", endDate: "" });
                    } else {
                      setForm({ ...form, holiday: false, weekdays: Number(value) });
                    }
                  }}
                >
                  {weekdayOptions.map((option) => (
                    <option key={option.value} value={option.value}>{option.label}</option>
                  ))}
                </select>
                {form.holiday && <small>内置 2025–2027 年国务院公布的放假安排；调休上班日按工作日处理。</small>}
                {!form.holiday && form.weekdays === 62 && <small>周一至周五，但排除法定节假日；调休上班日算工作日。</small>}
              </label>
              <label className="field">
                <span>计费倍率</span>
                <input
                  className="text-input"
                  type="number"
                  min="0.01"
                  max="100"
                  step="0.01"
                  value={form.multiplier}
                  onChange={(event) => setForm({ ...form, multiplier: event.target.value })}
                  placeholder="0.5"
                />
                <small>例如 0.5 表示按基础估算价 5 折计算；1 表示原价。</small>
              </label>
            </div>
            {!form.holiday && (
              <>
                <div className="form-grid two">
                  <label className="field">
                    <span>开始日期（可选）</span>
                    <input
                      className="text-input"
                      type="date"
                      value={form.startDate}
                      onChange={(event) => setForm({ ...form, startDate: event.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span>结束日期（可选）</span>
                    <input
                      className="text-input"
                      type="date"
                      value={form.endDate}
                      onChange={(event) => setForm({ ...form, endDate: event.target.value })}
                    />
                  </label>
                </div>
                <div className="field-help">
                  留空表示按上面的星期循环生效；填写日期范围后仅在该范围内生效（例如 2027-10-01 至 2027-10-07）。指定日期规则会覆盖同一模型的循环规则。
                </div>
              </>
            )}
            {form.holiday && (
              <div className="field-help">
                使用内置中国法定节假日日历（2025–2027）；调休上班日按工作日处理：不享受周末规则，适用工作日规则。法定节假日规则优先于工作日、周末和每天规则。
              </div>
            )}
            {!form.allDay && (
              <div className="form-grid two">
                <label className="field">
                  <span>开始时间</span>
                  <input
                    className="text-input"
                    type="time"
                    value={form.start}
                    onChange={(event) => setForm({ ...form, start: event.target.value })}
                  />
                </label>
                <label className="field">
                  <span>结束时间</span>
                  <input
                    className="text-input"
                    type="time"
                    value={form.end}
                    onChange={(event) => setForm({ ...form, end: event.target.value })}
                  />
                </label>
              </div>
            )}
            <div className="field-help">
              按网关时区 {timezone} 计算；支持跨午夜（例如 23:00–01:00 表示从所选日期的 23:00 到次日 01:00）。相同日期范围和星期的规则不能重叠；周末等更具体的星期规则可覆盖每天规则，法定节假日规则可覆盖星期规则。
            </div>
            <div className="form-switches">
              <div className="checkbox-row">
                <Toggle checked={form.allDay} label="全天生效" onChange={(next) => setForm({ ...form, allDay: next })} />
                <div>
                  <strong>全天生效</strong>
                  <small>忽略具体时间段，所选日期/星期的 00:00–24:00 都生效。</small>
                </div>
              </div>
              {!form.holiday && (
                <div className="checkbox-row">
                  <Toggle
                    checked={!form.excludeAdjusted}
                    label="调休上班日按工作日"
                    onChange={(next) => setForm({ ...form, excludeAdjusted: !next })}
                  />
                  <div>
                    <strong>调休上班日按工作日</strong>
                    <small>开启时调休上班的周六/周日算工作日、不命中周末规则；关闭后按原星期判断（按周六/周日算，会命中周末规则）。</small>
                  </div>
                </div>
              )}
              <div className="checkbox-row">
                <Toggle checked={form.enabled} label="启用分时规则" onChange={(next) => setForm({ ...form, enabled: next })} />
                <div>
                  <strong>启用这条规则</strong>
                  <small>停用后不参与费用估算。</small>
                </div>
              </div>
            </div>
            {formError && <div className="form-error">{formError}</div>}
          </form>
        </Modal>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除分时规则"
          message={
            <>
              确定删除分时规则 <strong>{deleting.name || deleting.model}</strong> 吗？该操作不可恢复。
            </>
          }
          confirmLabel="删除"
          danger
          busy={deleteBusy}
          onConfirm={() => void confirmDelete()}
          onClose={() => setDeleting(null)}
        />
      )}
    </section>
  );
}
