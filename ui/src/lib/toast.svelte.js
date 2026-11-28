let nextId = 1;

export const toasts = $state([]);

export const confirmState = $state({
  current: null,
});

function pushToast(tone, title, detail = "") {
  const id = nextId++;
  const item = { id, tone, title, detail };
  toasts.push(item);
  setTimeout(() => {
    dismissToast(id);
  }, tone === "error" ? 6000 : 3800);
  return id;
}

export function dismissToast(id) {
  const idx = toasts.findIndex((t) => t.id === id);
  if (idx !== -1) toasts.splice(idx, 1);
}

export const toast = {
  success: (title, detail = "") => pushToast("success", title, detail),
  error: (title, detail = "") => pushToast("error", title, detail),
  info: (title, detail = "") => pushToast("info", title, detail),
};

export function confirmDialog({
  title,
  description = "",
  confirmText = "Confirm",
  cancelText = "Cancel",
  danger = false,
}) {
  return new Promise((resolve) => {
    confirmState.current = {
      id: nextId++,
      title,
      description,
      confirmText,
      cancelText,
      danger,
      resolve,
    };
  });
}

export function answerConfirm(value) {
  const active = confirmState.current;
  if (!active) return;
  confirmState.current = null;
  active.resolve(Boolean(value));
}
