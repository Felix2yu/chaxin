// 无构建 vanilla JS 统一确认框：替代散落的 window.confirm。
// 契约与 React/Svelte/Vue 参考件一致：role=alertdialog、Esc/遮罩取消、
// Tab 焦点陷阱、body 滚动锁、危险操作初始焦点在取消、关闭后焦点归还 opener。

const DEFAULT_TITLE = '请确认';
const DEFAULT_CANCEL_TEXT = '取消';
const DEFAULT_CONFIRM_TEXT = '确认';

let active = null;

function isHTMLElement(value) {
  return value instanceof HTMLElement;
}

function buildDialog(options) {
  const host = document.getElementById('app-confirm-host') || document.createElement('div');
  host.id = 'app-confirm-host';

  const overlay = document.createElement('div');
  overlay.className = 'modal-backdrop confirm-overlay';
  overlay.setAttribute('data-confirm-overlay', '');

  const dialog = document.createElement('div');
  dialog.className = 'modal confirm-dialog';
  dialog.setAttribute('role', 'alertdialog');
  dialog.setAttribute('aria-modal', 'true');
  dialog.setAttribute('aria-labelledby', 'app-confirm-title');
  dialog.setAttribute('aria-describedby', 'app-confirm-message');
  dialog.tabIndex = -1;

  const head = document.createElement('div');
  head.className = 'modal__head';
  const title = document.createElement('div');
  title.className = 'modal__title';
  title.id = 'app-confirm-title';
  title.textContent = options.title || DEFAULT_TITLE;
  head.appendChild(title);

  const body = document.createElement('div');
  body.className = 'modal__body';
  const message = document.createElement('p');
  message.className = 'confirm-dialog__message';
  message.id = 'app-confirm-message';
  message.textContent = options.message || '';
  body.appendChild(message);

  const foot = document.createElement('div');
  foot.className = 'modal__foot';

  const cancelButton = document.createElement('button');
  cancelButton.type = 'button';
  cancelButton.className = 'btn';
  cancelButton.setAttribute('data-confirm-cancel', '');
  cancelButton.textContent = options.cancelText || DEFAULT_CANCEL_TEXT;

  const confirmButton = document.createElement('button');
  confirmButton.type = 'button';
  confirmButton.className = options.danger ? 'btn btn--danger-solid' : 'btn btn--primary';
  confirmButton.setAttribute('data-confirm-ok', '');
  confirmButton.textContent = options.confirmText || DEFAULT_CONFIRM_TEXT;

  foot.append(cancelButton, confirmButton);
  dialog.append(head, body, foot);
  overlay.appendChild(dialog);
  host.replaceChildren(overlay);

  if (!host.isConnected) document.body.appendChild(host);

  return { host, overlay, dialog, cancelButton, confirmButton };
}

function finish(state, result) {
  if (!state) return;
  document.removeEventListener('keydown', state.handleDocumentKeydown, true);
  state.host.replaceChildren();
  if (state.previousOverflow === null) {
    document.body.style.removeProperty('overflow');
  } else {
    document.body.style.overflow = state.previousOverflow;
  }

  const trigger = state.trigger;
  if (trigger && trigger !== document.body && trigger.isConnected) {
    queueMicrotask(() => trigger.focus());
  }

  active = null;
  state.resolve(result);
}

export function confirmDialog(input, extraOptions = {}) {
  const options =
    typeof input === 'string' ? { message: input, ...extraOptions } : { ...input };

  if (active) {
    const previous = active;
    active = null;
    finish(previous, false);
  }

  const trigger =
    document.activeElement && isHTMLElement(document.activeElement)
      ? document.activeElement
      : null;
  const previousOverflow = document.body.style.overflow;
  const elements = buildDialog(options);

  return new Promise((resolve) => {
    const state = {
      ...elements,
      options,
      trigger,
      previousOverflow,
      resolve,
      handleDocumentKeydown: null,
    };

    const cancel = () => {
      if (active === state) finish(state, false);
    };
    const confirm = () => {
      if (active === state) finish(state, true);
    };

    state.handleDocumentKeydown = (event) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        cancel();
        return;
      }

      if (event.key !== 'Tab') return;

      const first = state.cancelButton;
      const last = state.confirmButton;
      const current = document.activeElement;

      if (event.shiftKey && (current === first || !state.dialog.contains(current))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && current === last) {
        event.preventDefault();
        first.focus();
      }
    };

    state.overlay.addEventListener('mousedown', (event) => {
      if (event.target !== state.overlay) return;
      // 阻止遮罩抢走焦点，随后 finish 才能把焦点稳定归还给 opener。
      event.preventDefault();
      cancel();
    });
    state.cancelButton.addEventListener('click', cancel);
    state.confirmButton.addEventListener('click', confirm);
    document.addEventListener('keydown', state.handleDocumentKeydown, true);

    document.body.style.overflow = 'hidden';
    active = state;

    requestAnimationFrame(() => {
      (options.danger ? state.cancelButton : state.confirmButton).focus();
    });
  });
}
