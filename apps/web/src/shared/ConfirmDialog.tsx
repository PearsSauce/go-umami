import { AlertDialog, Button, Spinner } from "@heroui/react";
import type { ReactNode } from "react";

export interface ConfirmDialogProps {
  isOpen: boolean;
  title: string;
  description: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  status?: "danger" | "warning" | "accent";
  confirmVariant?: "danger" | "primary";
  isPending?: boolean;
  onConfirm: () => void | Promise<void>;
  onClose: () => void;
}

// 统一危险与不可逆操作二次确认弹窗（基于 HeroUI v3 AlertDialog，禁止遮罩误触关闭）。
export function ConfirmDialog({
  isOpen,
  title,
  description,
  confirmLabel = "确认删除",
  cancelLabel = "取消",
  status = "danger",
  confirmVariant = "danger",
  isPending = false,
  onConfirm,
  onClose,
}: ConfirmDialogProps) {
  return (
    <AlertDialog.Backdrop
      isOpen={isOpen}
      onOpenChange={(open) => {
        if (!open && !isPending) {
          onClose();
        }
      }}
      isDismissable={false}
      isKeyboardDismissDisabled={isPending}
      variant="blur"
    >
      <AlertDialog.Container size="sm">
        <AlertDialog.Dialog>
          <AlertDialog.Header>
            <AlertDialog.Icon status={status} />
            <AlertDialog.Heading>{title}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <div className="text-sm leading-relaxed text-muted">{description}</div>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="tertiary" isDisabled={isPending} onPress={onClose}>
              {cancelLabel}
            </Button>
            <Button
              variant={confirmVariant}
              isDisabled={isPending}
              onPress={() => {
                void onConfirm();
              }}
            >
              {isPending && <Spinner size="sm" color="current" />}
              <span>{confirmLabel}</span>
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}
