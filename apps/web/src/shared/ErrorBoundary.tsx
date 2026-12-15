import { Alert, Button, Card, Surface } from "@heroui/react";
import { Component, type ErrorInfo, type ReactNode } from "react";

import { RefreshIcon } from "./icons";

export interface ErrorBoundaryProps {
  children: ReactNode;
  resetKey?: string;
  title?: string;
  description?: string;
  onReset?: () => void;
}

interface ErrorBoundaryState {
  error: Error | null;
}

function isChunkLoadError(err: Error): boolean {
  const msg = `${err.name} ${err.message}`;
  return /ChunkLoadError|Loading chunk|Failed to fetch dynamically imported module|Importing a module script failed|Cross-origin script load denied/i.test(
    msg,
  );
}

// 全站视图与根级异常边界：拦截路由分块加载失败或渲染异常，防止整页白屏并提供一键重试与刷新入口。
export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps) {
    if (this.state.error && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ error: null });
    }
  }

  componentDidCatch(_error: Error, _info: ErrorInfo) {
    // 异常已被边界接管并以受控降级卡片呈现，不向外泄露内部堆栈。
  }

  private handleRetry = () => {
    this.setState({ error: null });
    this.props.onReset?.();
  };

  render() {
    const { error } = this.state;
    if (!error) {
      return this.props.children;
    }

    const chunkErr = isChunkLoadError(error);
    const heading = this.props.title ?? (chunkErr ? "页面资源已更新" : "视图渲染发生异常");
    const detail =
      this.props.description ??
      (chunkErr
        ? "检测到前端构建版本已更新或网络短暂波动，刷新页面即可加载最新静态资源。"
        : "当前子视图遇到非预期渲染错误，可尝试重新加载该视图或切换至其他页面。");

    return (
      <Card className="mx-auto my-8 max-w-xl">
        <Card.Content className="flex flex-col gap-4 py-6">
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>{heading}</Alert.Title>
              <Alert.Description>{detail}</Alert.Description>
            </Alert.Content>
          </Alert>

          <Surface variant="secondary" className="rounded-xl px-4 py-2.5 font-mono text-xs text-muted">
            {error.message || "未知渲染异常"}
          </Surface>

          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button size="sm" variant="secondary" onPress={this.handleRetry}>
              <RefreshIcon className="h-3.5 w-3.5" />
              <span>重试渲染</span>
            </Button>
            <Button size="sm" variant="primary" onPress={() => window.location.reload()}>
              刷新页面
            </Button>
          </div>
        </Card.Content>
      </Card>
    );
  }
}
