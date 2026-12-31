import { useEffect, useMemo, useState, type KeyboardEvent } from "react";
import { Check, ChevronDown, Loader2 } from "lucide-react";

interface ModelComboboxProps {
  id: string;
  value: string;
  onChange: (value: string) => void;
  models: string[];
  loading?: boolean;
  placeholder?: string;
}

const MAX_VISIBLE_OPTIONS = 200;

export function ModelCombobox({
  id,
  value,
  onChange,
  models,
  loading = false,
  placeholder = "搜索或输入上游模型名",
}: ModelComboboxProps) {
  const [open, setOpen] = useState(false);
  const [typing, setTyping] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const listId = `${id}-listbox`;

  const filteredModels = useMemo(() => {
    const needle = value.trim().toLowerCase();
    if (!typing || !needle) return models;
    return models.filter((model) => model.toLowerCase().includes(needle));
  }, [models, typing, value]);
  const visibleModels = filteredModels.slice(0, MAX_VISIBLE_OPTIONS);
  const showMenu = open && models.length > 0;

  useEffect(() => {
    setActiveIndex(-1);
  }, [models]);

  useEffect(() => {
    if (!showMenu || activeIndex < 0) return;
    document.getElementById(`${id}-option-${activeIndex}`)?.scrollIntoView({ block: "nearest" });
  }, [activeIndex, id, showMenu]);

  const choose = (model: string) => {
    onChange(model);
    setOpen(false);
    setTyping(false);
    setActiveIndex(-1);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "ArrowDown") {
      if (models.length === 0) return;
      event.preventDefault();
      if (!open) {
        setOpen(true);
        setTyping(false);
        setActiveIndex(visibleModels.length > 0 ? 0 : -1);
        return;
      }
      setActiveIndex((index) => {
        if (visibleModels.length === 0) return -1;
        return index < visibleModels.length - 1 ? index + 1 : 0;
      });
      return;
    }
    if (event.key === "ArrowUp") {
      if (!showMenu || visibleModels.length === 0) return;
      event.preventDefault();
      setActiveIndex((index) => (index <= 0 ? visibleModels.length - 1 : index - 1));
      return;
    }
    if (event.key === "Enter" && showMenu && activeIndex >= 0 && visibleModels[activeIndex]) {
      event.preventDefault();
      choose(visibleModels[activeIndex]);
      return;
    }
    if (event.key === "Escape" && open) {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      setTyping(false);
      setActiveIndex(-1);
    }
  };

  return (
    <div
      className="model-combobox"
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
          setOpen(false);
          setTyping(false);
          setActiveIndex(-1);
        }
      }}
    >
      <div className="model-combobox-control">
        <input
          id={id}
          className="text-input mono model-combobox-input"
          value={value}
          onChange={(event) => {
            onChange(event.target.value);
            setTyping(true);
            setOpen(true);
            setActiveIndex(-1);
          }}
          onFocus={() => {
            if (models.length > 0) {
              setOpen(true);
              setTyping(false);
            }
          }}
          onClick={() => {
            if (!open && models.length > 0) {
              setOpen(true);
              setTyping(false);
            }
          }}
          onKeyDown={onKeyDown}
          placeholder={placeholder}
          spellCheck={false}
          autoComplete="off"
          role="combobox"
          aria-label="上游模型名"
          aria-autocomplete="list"
          aria-expanded={showMenu}
          aria-controls={showMenu ? listId : undefined}
          aria-activedescendant={showMenu && activeIndex >= 0 ? `${id}-option-${activeIndex}` : undefined}
        />
        <span className="model-combobox-icon" aria-hidden="true">
          {loading ? (
            <Loader2 size={15} className="spin" />
          ) : models.length > 0 ? (
            <ChevronDown size={16} />
          ) : null}
        </span>
      </div>
      {showMenu && (
        <div id={listId} className="model-combobox-menu" role="listbox" aria-label="上游模型候选">
          {visibleModels.length === 0 ? (
            <div className="model-combobox-empty">没有匹配的模型，将按手动输入提交。</div>
          ) : (
            visibleModels.map((model, index) => (
              <button
                key={model}
                id={`${id}-option-${index}`}
                type="button"
                role="option"
                aria-selected={model === value}
                tabIndex={-1}
                className={`model-combobox-option${index === activeIndex ? " active" : ""}${
                  model === value ? " selected" : ""
                }`}
                onMouseDown={(event) => event.preventDefault()}
                onMouseMove={() => setActiveIndex(index)}
                onClick={() => choose(model)}
              >
                <span className="mono">{model}</span>
                {model === value && <Check size={14} aria-hidden="true" />}
              </button>
            ))
          )}
          {filteredModels.length > visibleModels.length && (
            <div className="model-combobox-more">
              还有 {filteredModels.length - visibleModels.length} 个模型，继续输入可缩小范围
            </div>
          )}
        </div>
      )}
    </div>
  );
}
