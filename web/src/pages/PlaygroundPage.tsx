import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
} from "react";
import { Link } from "react-router-dom";
import {
  Bot,
  Brain,
  ChevronDown,
  CircleAlert,
  Download,
  Image as ImageIcon,
  KeyRound,
  Loader2,
  MessageSquarePlus,
  MessageSquareText,
  PanelLeft,
  Plus,
  RotateCcw,
  Send,
  SlidersHorizontal,
  Sparkles,
  Square,
  Trash2,
  User,
  X,
} from "lucide-react";
import { api, type ApiKeyInfo, type RouteInfo } from "../api";
import { ConfirmDialog, Modal } from "../components/Modal";
import { CopyButton } from "../components/ui";
import { MarkdownContent } from "../components/MarkdownContent";
import { useToast } from "../toast";
import {
  cacheHitPercent,
  errorMessage,
  formatDateTimeShort,
  formatDuration,
  formatTokenCount,
} from "../utils";
import {
  createId,
  imageProxyUrl,
  isAbortError,
  loadPlaygroundState,
  requestImageGeneration,
  savePlaygroundState,
  streamChat,
  type ApiMessage,
  type GeneratedImage,
  type PlaygroundConversation,
  type PlaygroundMessage,
  type PlaygroundSettings,
  type PlaygroundState,
  type PlaygroundUsage,
} from "../playground";

const suggestions = [
  "用 Python 写一个快速排序，并解释时间复杂度",
  "解释一下 HTTP SSE 流式输出的工作原理",
  "帮我写一段校验邮箱的正则表达式",
];

const imageSuggestions = [
  "一只戴着宇航头盔的橘猫，扁平插画风格",
  "雨夜霓虹街道，赛博朋克电影感",
  "极简线条风格的科技 Logo，蓝紫渐变",
];

interface ImageGenerationRecord {
  id: string;
  prompt: string;
  model: string;
  createdAt: number;
  pending?: boolean;
  durationMs?: number;
  images: GeneratedImage[];
  usage?: PlaygroundUsage;
  error?: string;
}

function GeneratedImageView({ image, alt }: { image: GeneratedImage; alt: string }) {
  const [failed, setFailed] = useState(false);
  const src = image.dataUrl ?? (image.url ? imageProxyUrl(image.url) : "");
  if (!src) return null;
  if (failed) {
    return (
      <div className="pg-image-fallback">
        <CircleAlert size={16} />
        <span>图片加载失败（链接可能已过期）</span>
        <a href={src} target="_blank" rel="noreferrer">
          在新标签打开
        </a>
      </div>
    );
  }
  return (
    <div className="pg-image-item">
      <a href={src} target="_blank" rel="noreferrer" title="在新标签打开">
        <img src={src} alt={alt} loading="lazy" referrerPolicy="no-referrer" onError={() => setFailed(true)} />
      </a>
      <a className="pg-image-action" href={src} download="generated-image" title="下载图片" aria-label="下载图片">
        <Download size={14} />
        <span>下载</span>
      </a>
    </div>
  );
}

function ImageResultCard({ record }: { record: ImageGenerationRecord }) {
  const stats = record.usage ? messageUsageText(record.usage) : [];
  return (
    <article className="pg-image-card">
      <div className="pg-image-card-prompt">
        <div className="pg-msg-meta">
          {record.model} · {formatDateTimeShort(record.createdAt)}
        </div>
        <div className="pg-user-text">{record.prompt}</div>
      </div>
      {record.pending && (
        <div className="pg-pending">
          <Loader2 size={15} className="spin" />
          <span>正在生成图片…</span>
        </div>
      )}
      {record.error && (
        <div className="pg-msg-error">
          <CircleAlert size={15} />
          <span>{record.error}</span>
        </div>
      )}
      {record.images.length > 0 && (
        <div className="pg-image-grid">
          {record.images.map((image, index) => (
            <GeneratedImageView key={index} image={image} alt={record.prompt} />
          ))}
        </div>
      )}
      {!record.pending && (record.images.length > 0 || record.error) && (
        <div className="pg-msg-foot">
          <div className="pg-msg-stats">
            {record.durationMs !== undefined && <span>{formatDuration(record.durationMs)}</span>}
            {stats.map((item) => (
              <span key={item}>{item}</span>
            ))}
          </div>
          <div className="pg-msg-actions">
            <CopyButton text={record.prompt} iconOnly className="icon-btn small" label="复制提示词" />
          </div>
        </div>
      )}
    </article>
  );
}

function conversationTitle(text: string): string {
  const compact = text.replace(/\s+/g, " ").trim();
  return compact.length > 28 ? `${compact.slice(0, 28)}…` : compact || "新对话";
}

function buildHistory(messages: PlaygroundMessage[], systemPrompt: string): ApiMessage[] {
  const history: ApiMessage[] = [];
  const prompt = systemPrompt.trim();
  if (prompt) history.push({ role: "system", content: prompt });
  for (const message of messages) {
    if (message.role === "assistant" && (!message.content || message.error)) continue;
    if (message.role === "user" || message.content) {
      history.push({ role: message.role, content: message.content });
    }
  }
  return history;
}

function messageUsageText(usage: PlaygroundUsage): string[] {
  const parts: string[] = [];
  if (usage.prompt_tokens !== undefined) parts.push(`输入 ${formatTokenCount(usage.prompt_tokens)}`);
  if (usage.completion_tokens !== undefined) parts.push(`输出 ${formatTokenCount(usage.completion_tokens)}`);
  if (usage.prompt_tokens !== undefined) {
    const percent = cacheHitPercent({
      prompt_tokens: usage.prompt_tokens,
      cached_tokens: usage.cached_tokens ?? 0,
      cache_write_tokens: usage.cache_write_tokens,
    });
    if (percent !== null && percent > 0) parts.push(`缓存 ${percent.toFixed(0)}%`);
  }
  return parts;
}

function ThinkingBlock({ text, streaming }: { text: string; streaming: boolean }) {
  const [open, setOpen] = useState(streaming);
  useEffect(() => {
    setOpen(streaming);
  }, [streaming]);
  return (
    <div className="pg-thinking">
      <button
        type="button"
        className="pg-thinking-toggle"
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
      >
        <Brain size={14} />
        <span>{streaming ? "思考中…" : "已深度思考"}</span>
        <ChevronDown size={14} className={`pg-thinking-chevron${open ? " open" : ""}`} />
      </button>
      {open && <div className="pg-thinking-body">{text}</div>}
    </div>
  );
}

export function PlaygroundPage() {
  const toast = useToast();
  const [keys, setKeys] = useState<ApiKeyInfo[]>([]);
  const [chatModels, setChatModels] = useState<string[]>([]);
  const [imageModels, setImageModels] = useState<string[]>([]);
  const [metaLoading, setMetaLoading] = useState(true);
  const [metaError, setMetaError] = useState("");
  const [state, setState] = useState<PlaygroundState>(() => loadPlaygroundState());
  const [mode, setMode] = useState<"chat" | "image">("chat");
  const [input, setInput] = useState("");
  const [imageInput, setImageInput] = useState("");
  const [imageResults, setImageResults] = useState<ImageGenerationRecord[]>([]);
  const [imagePendingId, setImagePendingId] = useState<string | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [deleting, setDeleting] = useState<PlaygroundConversation | null>(null);
  const [creatingKey, setCreatingKey] = useState(false);
  const [streamInfo, setStreamInfo] = useState<{ convId: string; messageId: string } | null>(null);

  const stateRef = useRef(state);
  stateRef.current = state;
  const streamAbortRef = useRef<AbortController | null>(null);
  const imageAbortRef = useRef<AbortController | null>(null);
  const secretsRef = useRef<Record<number, string>>({});
  const rootRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const imageScrollRef = useRef<HTMLDivElement>(null);
  const stickRef = useRef(true);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const imageTextareaRef = useRef<HTMLTextAreaElement>(null);
  const composingRef = useRef(false);

  // Persist history in the browser only; debounced so streaming tokens do not
  // hit localStorage on every frame.
  useEffect(() => {
    const timer = window.setTimeout(() => savePlaygroundState(state), 400);
    return () => window.clearTimeout(timer);
  }, [state]);

  useEffect(() => {
    const flush = () => savePlaygroundState(stateRef.current);
    window.addEventListener("pagehide", flush);
    return () => window.removeEventListener("pagehide", flush);
  }, []);

  // Fit the chat panel to the viewport so the composer stays visible on desktop
  // and mobile without scrolling the page.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const update = () => {
      const parent = el.parentElement;
      const paddingBottom = parent ? parseFloat(window.getComputedStyle(parent).paddingBottom) || 0 : 0;
      const rect = el.getBoundingClientRect();
      const viewport = window.visualViewport?.height ?? window.innerHeight;
      const available = Math.floor(viewport - rect.top - paddingBottom);
      el.style.height = `${Math.max(360, available)}px`;
    };
    update();
    const raf = window.requestAnimationFrame(update);
    window.addEventListener("resize", update);
    window.addEventListener("orientationchange", update);
    window.visualViewport?.addEventListener("resize", update);
    return () => {
      window.cancelAnimationFrame(raf);
      window.removeEventListener("resize", update);
      window.removeEventListener("orientationchange", update);
      window.visualViewport?.removeEventListener("resize", update);
    };
  }, []);

  const loadMeta = useCallback(async () => {
    setMetaLoading(true);
    setMetaError("");
    try {
      const [keyData, routeData] = await Promise.all([
        api.get<{ items: ApiKeyInfo[] }>("/api/keys"),
        api.get<{ items: RouteInfo[] }>("/api/routes"),
      ]);
      const list = keyData.items ?? [];
      const routeItems = routeData.items ?? [];
      const models = Array.from(
        new Set(
          routeItems
            .filter((route) => route.capability === "chat" && route.enabled && route.alias.trim())
            .map((route) => route.alias),
        ),
      );
      const imageAliases = Array.from(
        new Set(
          routeItems
            .filter((route) => route.capability === "images_generation" && route.enabled && route.alias.trim())
            .map((route) => route.alias),
        ),
      );
      setKeys(list);
      setChatModels(models);
      setImageModels(imageAliases);
      setState((prev) => {
        const settings: PlaygroundSettings = { ...prev.settings };
        if (models.length > 0 && !models.includes(settings.model)) settings.model = models[0];
        if (imageAliases.length > 0 && !imageAliases.includes(settings.imageModel)) {
          settings.imageModel = imageAliases[0];
        }
        const enabled = list.filter((key) => key.enabled);
        if (enabled.length > 0 && !enabled.some((key) => key.id === settings.keyId)) {
          settings.keyId = enabled[0].id;
        }
        return { ...prev, settings };
      });
    } catch (err) {
      setMetaError(errorMessage(err));
    } finally {
      setMetaLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadMeta();
  }, [loadMeta]);

  const enabledKeys = useMemo(() => keys.filter((key) => key.enabled), [keys]);
  const selectedKey = useMemo(
    () => enabledKeys.find((key) => key.id === state.settings.keyId) ?? enabledKeys[0] ?? null,
    [enabledKeys, state.settings.keyId],
  );
  const sortedConversations = useMemo(
    () => [...state.conversations].sort((a, b) => b.updatedAt - a.updatedAt),
    [state.conversations],
  );
  const activeConversation = state.conversations.find((conversation) => conversation.id === state.activeId) ?? null;
  const activeMessages = activeConversation?.messages;

  const scrollToBottom = useCallback(() => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  useEffect(() => {
    stickRef.current = true;
    scrollToBottom();
  }, [state.activeId, scrollToBottom]);

  useEffect(() => {
    if (stickRef.current) scrollToBottom();
  }, [activeMessages, scrollToBottom]);

  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 168)}px`;
  }, [input]);

  useEffect(() => {
    const el = imageTextareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 168)}px`;
  }, [imageInput]);

  useEffect(() => {
    if (mode !== "image") return;
    const el = imageScrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [imageResults, mode]);

  const ensureSecret = useCallback(async (keyId: number): Promise<string> => {
    const cached = secretsRef.current[keyId];
    if (cached) return cached;
    const result = await api.post<{ secret: string }>(`/api/keys/${keyId}/reveal`);
    secretsRef.current[keyId] = result.secret;
    return result.secret;
  }, []);

  const patchConversation = useCallback(
    (convId: string, updater: (conversation: PlaygroundConversation) => PlaygroundConversation) => {
      setState((prev) => ({
        ...prev,
        conversations: prev.conversations.map((conversation) =>
          conversation.id === convId ? updater(conversation) : conversation,
        ),
      }));
    },
    [],
  );

  const patchMessage = useCallback(
    (convId: string, messageId: string, updater: (message: PlaygroundMessage) => PlaygroundMessage) => {
      patchConversation(convId, (conversation) => ({
        ...conversation,
        messages: conversation.messages.map((message) => (message.id === messageId ? updater(message) : message)),
      }));
    },
    [patchConversation],
  );

  const runCompletion = useCallback(
    async (convId: string, messageId: string, requestMessages: ApiMessage[], model: string) => {
      const keyId = selectedKey?.id;
      if (!keyId) {
        patchMessage(convId, messageId, (message) => ({ ...message, error: "还没有可用的 API Key" }));
        return;
      }
      const controller = new AbortController();
      streamAbortRef.current = controller;
      setStreamInfo({ convId, messageId });
      const startedAt = performance.now();

      let pendingContent = "";
      let pendingReasoning = "";
      let pendingUsage: PlaygroundUsage | undefined;
      let scheduled = false;

      const flush = () => {
        scheduled = false;
        if (!pendingContent && !pendingReasoning && !pendingUsage) return;
        const addContent = pendingContent;
        const addReasoning = pendingReasoning;
        const nextUsage = pendingUsage;
        pendingContent = "";
        pendingReasoning = "";
        pendingUsage = undefined;
        patchMessage(convId, messageId, (message) => ({
          ...message,
          content: addContent ? message.content + addContent : message.content,
          reasoning: addReasoning ? (message.reasoning ?? "") + addReasoning : message.reasoning,
          usage: nextUsage ?? message.usage,
        }));
      };
      const scheduleFlush = () => {
        if (scheduled) return;
        scheduled = true;
        window.requestAnimationFrame(flush);
      };

      try {
        const secret = await ensureSecret(keyId);
        await streamChat({
          key: secret,
          model,
          messages: requestMessages,
          temperature: stateRef.current.settings.temperature,
          signal: controller.signal,
          onContent: (delta) => {
            pendingContent += delta;
            scheduleFlush();
          },
          onReasoning: (delta) => {
            pendingReasoning += delta;
            scheduleFlush();
          },
          onUsage: (usage) => {
            pendingUsage = usage;
            scheduleFlush();
          },
        });
      } catch (err) {
        if (!isAbortError(err, controller.signal)) {
          flush();
          patchMessage(convId, messageId, (message) => ({ ...message, error: errorMessage(err) }));
        }
      } finally {
        flush();
        const durationMs = Math.round(performance.now() - startedAt);
        patchMessage(convId, messageId, (message) => ({ ...message, durationMs }));
        patchConversation(convId, (conversation) => ({ ...conversation, updatedAt: Date.now() }));
        if (streamAbortRef.current === controller) {
          streamAbortRef.current = null;
          setStreamInfo(null);
        }
      }
    },
    [ensureSecret, patchConversation, patchMessage, selectedKey],
  );

  const sendMessage = useCallback(
    (rawText?: string) => {
      const text = (rawText ?? input).trim();
      if (!text || streamInfo) return;
      if (!selectedKey) {
        toast.error("请先创建或启用一个 API Key");
        setSettingsOpen(true);
        return;
      }
      const model = stateRef.current.settings.model;
      if (!model) {
        toast.error("还没有可用的对话模型路由");
        return;
      }
      const now = Date.now();
      const userMessage: PlaygroundMessage = { id: createId(), role: "user", content: text, createdAt: now };
      const assistantMessage: PlaygroundMessage = {
        id: createId(),
        role: "assistant",
        content: "",
        model,
        createdAt: now + 1,
      };
      const current = stateRef.current;
      const existing = current.conversations.find((conversation) => conversation.id === current.activeId);
      const history = buildHistory(existing?.messages ?? [], current.settings.systemPrompt);
      history.push({ role: "user", content: text });

      let convId: string;
      if (existing) {
        convId = existing.id;
        patchConversation(convId, (conversation) => ({
          ...conversation,
          title: conversation.messages.length === 0 ? conversationTitle(text) : conversation.title,
          messages: [...conversation.messages, userMessage, assistantMessage],
          updatedAt: now,
        }));
      } else {
        convId = createId();
        const conversation: PlaygroundConversation = {
          id: convId,
          title: conversationTitle(text),
          messages: [userMessage, assistantMessage],
          createdAt: now,
          updatedAt: now,
        };
        setState((prev) => ({ ...prev, conversations: [conversation, ...prev.conversations], activeId: convId }));
      }
      setInput("");
      stickRef.current = true;
      window.requestAnimationFrame(() => textareaRef.current?.focus());
      void runCompletion(convId, assistantMessage.id, history, model);
    },
    [input, patchConversation, runCompletion, selectedKey, streamInfo, toast],
  );

  const regenerate = useCallback(
    (messageId: string) => {
      if (streamInfo) return;
      if (!selectedKey) {
        toast.error("请先创建或启用一个 API Key");
        return;
      }
      const model = stateRef.current.settings.model;
      if (!model) {
        toast.error("还没有可用的对话模型路由");
        return;
      }
      const current = stateRef.current;
      const conversation = current.conversations.find((item) => item.id === current.activeId);
      if (!conversation) return;
      const index = conversation.messages.findIndex((message) => message.id === messageId);
      if (index < 0) return;
      const before = conversation.messages.slice(0, index);
      const history = buildHistory(before, current.settings.systemPrompt);
      if (!history.some((message) => message.role === "user")) return;
      const replacement: PlaygroundMessage = {
        id: createId(),
        role: "assistant",
        content: "",
        model,
        createdAt: Date.now(),
      };
      const now = Date.now();
      patchConversation(conversation.id, (item) => ({
        ...item,
        messages: [...before, replacement],
        updatedAt: now,
      }));
      stickRef.current = true;
      void runCompletion(conversation.id, replacement.id, history, model);
    },
    [patchConversation, runCompletion, selectedKey, streamInfo, toast],
  );

  const stopGeneration = useCallback(() => {
    streamAbortRef.current?.abort();
  }, []);

  const generateImage = useCallback(async () => {
    const prompt = imageInput.trim();
    if (!prompt || imagePendingId) return;
    if (!selectedKey) {
      toast.error("请先创建或启用一个 API Key");
      setSettingsOpen(true);
      return;
    }
    const model = stateRef.current.settings.imageModel;
    if (!model) {
      toast.error("还没有可用的生图模型路由");
      return;
    }
    const record: ImageGenerationRecord = {
      id: createId(),
      prompt,
      model,
      createdAt: Date.now(),
      pending: true,
      images: [],
    };
    setImageResults((prev) => [...prev, record]);
    setImageInput("");
    const controller = new AbortController();
    imageAbortRef.current = controller;
    setImagePendingId(record.id);
    const startedAt = performance.now();
    try {
      const secret = await ensureSecret(selectedKey.id);
      const result = await requestImageGeneration({ key: secret, model, prompt, signal: controller.signal });
      const durationMs = Math.round(performance.now() - startedAt);
      setImageResults((prev) =>
        prev.map((item) =>
          item.id === record.id
            ? { ...item, pending: false, images: result.images, usage: result.usage, durationMs }
            : item,
        ),
      );
    } catch (err) {
      if (isAbortError(err, controller.signal)) {
        setImageResults((prev) => prev.filter((item) => item.id !== record.id));
      } else {
        const message = errorMessage(err);
        setImageResults((prev) =>
          prev.map((item) =>
            item.id === record.id
              ? { ...item, pending: false, error: message, durationMs: Math.round(performance.now() - startedAt) }
              : item,
          ),
        );
      }
    } finally {
      if (imageAbortRef.current === controller) {
        imageAbortRef.current = null;
        setImagePendingId(null);
      }
    }
  }, [ensureSecret, imageInput, imagePendingId, selectedKey, toast]);

  const stopImageGeneration = useCallback(() => {
    imageAbortRef.current?.abort();
  }, []);

  const startNewConversation = useCallback(() => {
    streamAbortRef.current?.abort();
    setState((prev) => ({ ...prev, activeId: null }));
    setDrawerOpen(false);
    setInput("");
    window.requestAnimationFrame(() => textareaRef.current?.focus());
  }, []);

  const openConversation = useCallback((id: string) => {
    setState((prev) => ({ ...prev, activeId: id }));
    setDrawerOpen(false);
  }, []);

  const confirmDeleteConversation = useCallback(() => {
    if (!deleting) return;
    if (streamInfo?.convId === deleting.id) streamAbortRef.current?.abort();
    const targetId = deleting.id;
    setState((prev) => ({
      ...prev,
      conversations: prev.conversations.filter((conversation) => conversation.id !== targetId),
      activeId: prev.activeId === targetId ? null : prev.activeId,
    }));
    setDeleting(null);
    toast.success("对话已删除");
  }, [deleting, streamInfo, toast]);

  const createPlaygroundKey = useCallback(async () => {
    if (creatingKey) return;
    setCreatingKey(true);
    try {
      const result = await api.post<{ key: ApiKeyInfo; secret: string }>("/api/keys", { name: "Playground" });
      secretsRef.current[result.key.id] = result.secret;
      setKeys((current) => [result.key, ...current]);
      setState((prev) => ({ ...prev, settings: { ...prev.settings, keyId: result.key.id } }));
      toast.success("已创建测试 Key「Playground」");
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setCreatingKey(false);
    }
  }, [creatingKey, toast]);

  const submit = (event?: FormEvent) => {
    event?.preventDefault();
    if (streamInfo) return;
    sendMessage();
  };

  const onComposerKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing && !composingRef.current) {
      event.preventDefault();
      if (!streamInfo) sendMessage();
    }
  };

  const onScrollMessages = () => {
    const el = scrollRef.current;
    if (!el) return;
    stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 96;
  };

  const composerDisabled = metaLoading || !state.settings.model;
  const showWelcome = !activeConversation || activeConversation.messages.length === 0;
  const isImageMode = mode === "image";
  const activeModels = isImageMode ? imageModels : chatModels;
  const activeModel = isImageMode ? state.settings.imageModel : state.settings.model;
  const selectModel = (value: string) => {
    setState((prev) => ({
      ...prev,
      settings: { ...prev.settings, ...(isImageMode ? { imageModel: value } : { model: value }) },
    }));
  };
  const imageComposerDisabled = metaLoading || !state.settings.imageModel;
  const imageComposerPlaceholder = imageComposerDisabled
    ? metaLoading
      ? "正在加载模型与 API Key…"
      : "请先配置生图模型路由"
    : imagePendingId
      ? "正在生成图片…"
      : "描述你想生成的图片…";
  const submitImage = (event?: FormEvent) => {
    event?.preventDefault();
    if (imagePendingId) return;
    void generateImage();
  };
  const onImageKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing && !composingRef.current) {
      event.preventDefault();
      if (!imagePendingId) void generateImage();
    }
  };

  return (
    <div className="page pg-page" ref={rootRef}>
      <div className="panel pg-shell">
        <div className="pg-layout">
          {mode === "chat" && drawerOpen && (
            <div className="pg-sidebar-backdrop" onClick={() => setDrawerOpen(false)} aria-hidden="true" />
          )}
          {mode === "chat" && (
            <aside className={`pg-sidebar${drawerOpen ? " open" : ""}`} aria-label="历史对话">
            <div className="pg-sidebar-head">
              <div className="pg-sidebar-title">对话</div>
              <div className="pg-sidebar-head-actions">
                <button type="button" className="btn btn-secondary btn-sm" onClick={startNewConversation}>
                  <MessageSquarePlus size={15} />
                  新建
                </button>
                <button
                  type="button"
                  className="icon-btn small pg-sidebar-close"
                  aria-label="收起会话列表"
                  onClick={() => setDrawerOpen(false)}
                >
                  <X size={17} />
                </button>
              </div>
            </div>
            {sortedConversations.length === 0 ? (
              <div className="pg-sidebar-empty">还没有历史对话</div>
            ) : (
              <div className="pg-conv-list">
                {sortedConversations.map((conversation) => (
                  <div
                    key={conversation.id}
                    className={`pg-conv${conversation.id === state.activeId ? " active" : ""}`}
                  >
                    <button
                      type="button"
                      className="pg-conv-main"
                      onClick={() => openConversation(conversation.id)}
                      title={conversation.title}
                    >
                      <span className="pg-conv-title">{conversation.title}</span>
                      <span className="pg-conv-sub">
                        {formatDateTimeShort(conversation.updatedAt)} · {conversation.messages.length} 条
                      </span>
                    </button>
                    <button
                      type="button"
                      className="icon-btn small pg-conv-delete"
                      aria-label={`删除对话 ${conversation.title}`}
                      title="删除对话"
                      onClick={() => setDeleting(conversation)}
                    >
                      <Trash2 size={15} />
                    </button>
                  </div>
                ))}
              </div>
            )}
            <div className="pg-sidebar-foot">历史对话只保存在当前浏览器，不会写入网关日志。</div>
          </aside>
          )}

          <section className="pg-chat">
            <header className="pg-chat-head">
              {mode === "chat" && (
                <button
                  type="button"
                  className="icon-btn pg-sidebar-toggle"
                  aria-label="打开会话列表"
                  onClick={() => setDrawerOpen((value) => !value)}
                >
                  <PanelLeft size={18} />
                </button>
              )}
              <div className="pg-tabs" role="tablist" aria-label="测试模式">
                <button
                  type="button"
                  role="tab"
                  aria-selected={mode === "chat"}
                  className={`pg-tab${mode === "chat" ? " active" : ""}`}
                  onClick={() => setMode("chat")}
                >
                  <MessageSquareText size={14} />
                  <span>对话</span>
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={mode === "image"}
                  className={`pg-tab${mode === "image" ? " active" : ""}`}
                  onClick={() => {
                    setMode("image");
                    setDrawerOpen(false);
                  }}
                >
                  <ImageIcon size={14} />
                  <span>生图</span>
                </button>
              </div>
              <div className="pg-chat-head-main">
                <select
                  className="text-input select-input pg-model-select"
                  value={activeModels.includes(activeModel) ? activeModel : ""}
                  aria-label="选择模型"
                  disabled={activeModels.length === 0}
                  onChange={(event) => selectModel(event.target.value)}
                >
                  {!activeModels.includes(activeModel) && (
                    <option value="" disabled>
                      {activeModels.length === 0 ? "暂无可用模型" : "选择模型"}
                    </option>
                  )}
                  {activeModels.map((model) => (
                    <option key={model} value={model}>
                      {model}
                    </option>
                  ))}
                </select>
                {selectedKey && (
                  <span className="pg-key-chip" title={`API Key：${selectedKey.name}`}>
                    <KeyRound size={13} />
                    <span>{selectedKey.name}</span>
                  </span>
                )}
              </div>
              <button
                type="button"
                className="btn btn-secondary btn-sm pg-settings-btn"
                onClick={() => setSettingsOpen(true)}
                title="API Key 与对话参数"
              >
                <SlidersHorizontal size={15} />
                <span>参数</span>
              </button>
            </header>

            {metaError && (
              <div className="notice notice-danger pg-banner">
                <span>{metaError}</span>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => void loadMeta()}>
                  重试
                </button>
              </div>
            )}
            {!metaLoading && !metaError && !selectedKey && (
              <div className="notice notice-warning pg-banner">
                <span>没有可用的 API Key，无法调用 /v1 接口。</span>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => void createPlaygroundKey()}
                  disabled={creatingKey}
                >
                  {creatingKey ? <Loader2 size={14} className="spin" /> : <Plus size={14} />}
                  创建测试 Key
                </button>
              </div>
            )}
            {isImageMode ? (
              <>
                {!metaLoading && !metaError && imageModels.length === 0 && (
                  <div className="notice notice-warning pg-banner">
                    <span>还没有启用的生图模型路由。</span>
                    <Link to="/routes" className="btn btn-secondary btn-sm">
                      去配置模型路由
                    </Link>
                  </div>
                )}
                <div
                  className="pg-image-area"
                  ref={(el) => {
                    imageScrollRef.current = el;
                  }}
                >
                  {imageResults.length === 0 ? (
                    <div className="pg-welcome pg-image-welcome">
                      <div className="pg-welcome-icon">
                        <ImageIcon size={26} />
                      </div>
                      <h2>生图测试</h2>
                      <p>
                        提示词通过网关 <code>/v1/images/generations</code> 转发。结果仅保留在当前页面，刷新后清空；
                        <code>b64_json</code> 直接内嵌显示，<code>url</code> 经管理员图片代理加载。
                      </p>
                      <div className="pg-suggestions">
                        {imageSuggestions.map((item) => (
                          <button
                            key={item}
                            type="button"
                            className="pg-suggestion"
                            onClick={() => {
                              setImageInput(item);
                              window.requestAnimationFrame(() => imageTextareaRef.current?.focus());
                            }}
                          >
                            {item}
                          </button>
                        ))}
                      </div>
                    </div>
                  ) : (
                    imageResults.map((record) => <ImageResultCard key={record.id} record={record} />)
                  )}
                </div>
                <form className="pg-composer pg-image-composer" onSubmit={submitImage}>
                  <textarea
                    ref={imageTextareaRef}
                    className="pg-textarea pg-image-textarea"
                    rows={3}
                    value={imageInput}
                    placeholder={imageComposerPlaceholder}
                    aria-label="图片提示词"
                    disabled={imageComposerDisabled}
                    onChange={(event) => setImageInput(event.target.value)}
                    onKeyDown={onImageKeyDown}
                    onCompositionStart={() => {
                      composingRef.current = true;
                    }}
                    onCompositionEnd={() => {
                      composingRef.current = false;
                    }}
                  />
                  <div className="pg-composer-foot">
                    <span className="pg-composer-hint">Enter 生成 · Shift+Enter 换行</span>
                    {imagePendingId ? (
                      <button type="button" className="btn btn-secondary btn-sm pg-send-btn" onClick={stopImageGeneration}>
                        <Square size={13} />
                        停止
                      </button>
                    ) : (
                      <button
                        type="submit"
                        className="btn btn-primary btn-sm pg-send-btn"
                        disabled={imageComposerDisabled || !imageInput.trim()}
                      >
                        <Sparkles size={14} />
                        生成
                      </button>
                    )}
                  </div>
                </form>
              </>
            ) : (
              <>
                {!metaLoading && !metaError && chatModels.length === 0 && (
                  <div className="notice notice-warning pg-banner">
                    <span>还没有启用的对话模型路由。</span>
                    <Link to="/routes" className="btn btn-secondary btn-sm">
                      去配置模型路由
                    </Link>
                  </div>
                )}

            <div className="pg-messages" ref={scrollRef} onScroll={onScrollMessages}>
              {showWelcome ? (
                <div className="pg-welcome">
                  <div className="pg-welcome-icon">
                    <MessageSquareText size={26} />
                  </div>
                  <h2>对话测试</h2>
                  <p>
                    消息通过网关 <code>/v1/chat/completions</code> 转发到模型路由，支持流式输出、思考过程与多轮上下文，请求会记入请求日志。
                  </p>
                  <div className="pg-suggestions">
                    {suggestions.map((item) => (
                      <button
                        key={item}
                        type="button"
                        className="pg-suggestion"
                        onClick={() => {
                          setInput(item);
                          window.requestAnimationFrame(() => textareaRef.current?.focus());
                        }}
                      >
                        {item}
                      </button>
                    ))}
                  </div>
                </div>
              ) : (
                activeConversation?.messages.map((message, index, list) => {
                  const isStreaming =
                    streamInfo?.convId === activeConversation.id && streamInfo.messageId === message.id;
                  const isLast = index === list.length - 1;
                  const stats = message.usage ? messageUsageText(message.usage) : [];
                  return (
                    <div key={message.id} className={`pg-msg pg-msg-${message.role}`}>
                      <div className="pg-avatar" aria-hidden="true">
                        {message.role === "user" ? <User size={15} /> : <Bot size={16} />}
                      </div>
                      <div className="pg-msg-main">
                        <div className="pg-msg-meta">{message.role === "user" ? "你" : message.model || "助手"}</div>
                        {message.reasoning && (
                          <ThinkingBlock text={message.reasoning} streaming={isStreaming && !message.content && !message.error} />
                        )}
                        {message.content &&
                          (message.role === "assistant" ? (
                            <MarkdownContent content={message.content} />
                          ) : (
                            <div className="pg-user-text">{message.content}</div>
                          ))}
                        {message.role === "assistant" && isStreaming && !message.content && !message.reasoning && (
                          <div className="pg-pending">
                            <Loader2 size={15} className="spin" />
                            <span>模型正在思考…</span>
                          </div>
                        )}
                        {isStreaming && (message.content || message.reasoning) && (
                          <span className="pg-cursor" aria-hidden="true" />
                        )}
                        {message.error && (
                          <div className="pg-msg-error">
                            <CircleAlert size={15} />
                            <span>{message.error}</span>
                          </div>
                        )}
                        {message.role === "assistant" && !isStreaming && (message.content || message.error) && (
                          <div className="pg-msg-foot">
                            <div className="pg-msg-stats">
                              {message.durationMs !== undefined && <span>{formatDuration(message.durationMs)}</span>}
                              {stats.map((item) => (
                                <span key={item}>{item}</span>
                              ))}
                            </div>
                            <div className="pg-msg-actions">
                              {message.content && (
                                <CopyButton text={message.content} iconOnly className="icon-btn small" label="复制回复" />
                              )}
                              {isLast && !streamInfo && (
                                <button
                                  type="button"
                                  className="icon-btn small"
                                  title={message.error ? "重试" : "重新生成"}
                                  aria-label={message.error ? "重试" : "重新生成"}
                                  onClick={() => regenerate(message.id)}
                                >
                                  <RotateCcw size={15} />
                                </button>
                              )}
                            </div>
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })
              )}
            </div>

            <form className="pg-composer" onSubmit={submit}>
              <textarea
                ref={textareaRef}
                className="pg-textarea"
                rows={1}
                value={input}
                placeholder={
                  composerDisabled
                    ? metaLoading
                      ? "正在加载模型与 API Key…"
                      : "请先配置对话模型路由"
                    : streamInfo
                      ? "正在生成回复…"
                      : "给模型发送消息…"
                }
                aria-label="消息内容"
                disabled={composerDisabled}
                onChange={(event) => setInput(event.target.value)}
                onKeyDown={onComposerKeyDown}
                onCompositionStart={() => {
                  composingRef.current = true;
                }}
                onCompositionEnd={() => {
                  composingRef.current = false;
                }}
              />
              <div className="pg-composer-foot">
                <span className="pg-composer-hint">Enter 发送 · Shift+Enter 换行</span>
                {streamInfo ? (
                  <button type="button" className="btn btn-secondary btn-sm pg-send-btn" onClick={stopGeneration}>
                    <Square size={13} />
                    停止
                  </button>
                ) : (
                  <button
                    type="submit"
                    className="btn btn-primary btn-sm pg-send-btn"
                    disabled={composerDisabled || !input.trim()}
                  >
                    <Send size={14} />
                    发送
                  </button>
                )}
              </div>
            </form>
              </>
            )}
          </section>
        </div>
      </div>

      {settingsOpen && (
        <Modal
          title="API Key 与对话参数"
          size="sm"
          onClose={() => setSettingsOpen(false)}
          footer={
            <button type="button" className="btn btn-primary" onClick={() => setSettingsOpen(false)}>
              完成
            </button>
          }
        >
          <div className="form-stack">
            <label className="field">
              <span>API Key</span>
              <select
                className="text-input select-input"
                value={selectedKey?.id ?? 0}
                disabled={enabledKeys.length === 0}
                onChange={(event) => {
                  const keyId = Number(event.target.value);
                  setState((prev) => ({ ...prev, settings: { ...prev.settings, keyId } }));
                }}
              >
                {enabledKeys.length === 0 && <option value={0}>暂无可用 Key</option>}
                {enabledKeys.map((key) => (
                  <option key={key.id} value={key.id}>
                    {key.name}（{key.prefix}…）
                  </option>
                ))}
              </select>
              <div className="field-help">对话与生图使用此 Key 调用 /v1 接口，并计入请求日志与用量统计。</div>
            </label>
            <label className="field">
              <span>系统提示词（可选）</span>
              <textarea
                className="text-input text-area"
                rows={4}
                value={state.settings.systemPrompt}
                placeholder="例如：你是一个简洁的中文助手。"
                onChange={(event) =>
                  setState((prev) => ({
                    ...prev,
                    settings: { ...prev.settings, systemPrompt: event.target.value },
                  }))
                }
              />
            </label>
            <label className="field">
              <span>温度 Temperature</span>
              <input
                className="text-input"
                type="number"
                min={0}
                max={2}
                step={0.1}
                placeholder="默认（不传）"
                value={state.settings.temperature === null ? "" : String(state.settings.temperature)}
                onChange={(event) => {
                  const raw = event.target.value.trim();
                  let temperature: number | null = null;
                  if (raw !== "") {
                    const parsed = Number(raw);
                    if (Number.isFinite(parsed)) temperature = Math.min(2, Math.max(0, parsed));
                  }
                  setState((prev) => ({ ...prev, settings: { ...prev.settings, temperature } }));
                }}
              />
              <div className="field-help">留空则不传 temperature，使用上游默认值。</div>
            </label>
          </div>
        </Modal>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除对话"
          message={`将删除「${deleting.title}」及其中的全部消息，此操作不可恢复。`}
          confirmLabel="删除"
          danger
          onConfirm={confirmDeleteConversation}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  );
}
