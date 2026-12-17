import { prepareIcons } from "./menu-icons.js";

const menuEvent = "jadeview:menu";
const types = new Set(["normal", "submenu", "separator", "checkbox", "radio"]);
let nextMenuId = 0;

function makeTemplate(template) {
  const ids = new Set();
  let count = 0;
  function walk(rows, depth, parent) {
    if (!Array.isArray(rows) || depth > 3) throw new TypeError("Invalid menu template.");
    return rows.map((row, index) => {
      const type = row.type ?? (row.submenu ? "submenu" : "normal");
      const id = row.id ?? `@jade/${parent}${index}`;
      if (++count > 512 || !types.has(type) || typeof id !== "string" || !id.trim() || ids.has(id)) {
        throw new TypeError("Invalid or duplicate menu item.");
      }
      if (typeof (row.label ?? "") !== "string" || (row.click !== undefined && typeof row.click !== "function")) {
        throw new TypeError("Invalid menu item label or click callback.");
      }
      ids.add(id);
      return {
        id, label: row.label ?? "", type, role: row.role?.toLowerCase() ?? "",
        checked: (type === "checkbox" || type === "radio") && row.checked === true,
        enabled: row.enabled !== false, visible: row.visible !== false,
        icon: row.icon, click: row.click,
        children: type === "submenu" ? walk(row.submenu, depth + 1, `${parent}${index}/`) : [],
      };
    });
  }
  return walk(template, 0, "");
}

function itemById(items, id) {
  for (const item of items) {
    if (item.id === id) return { item, siblings: items };
    const child = itemById(item.children, id);
    if (child) return child;
  }
}

function viewOf(item) {
  const { id, label, type, checked, enabled, visible, role } = item;
  return { id, label, type, checked, enabled, visible, role: role || undefined };
}

function exportItems(items) {
  return items.map(item => ({
    ...viewOf(item), icon: item.icon, click: item.click,
    submenu: item.children.length ? exportItems(item.children) : undefined,
  }));
}

function iconSize() {
  return Math.min(64, Math.max(16, Math.ceil(16 * (globalThis.devicePixelRatio || 1))));
}

export function createMenuAPI(native, subscribe, requireMenuFeature) {
  const menus = new Map();
  const bindingQueues = new Map();
  const bindings = new Map();
  let unsubscribe;
  let bindInstance;

  function listen(menu) {
    unsubscribe ??= subscribe(menuEvent, event => menus.get(event.menuId)?.receive(event));
    menus.set(menu.id, menu);
  }

  function unlisten(id) {
    menus.delete(id);
    if (!menus.size && unsubscribe) {
      unsubscribe();
      unsubscribe = undefined;
    }
  }

  function bind(operation, menu) {
    if (menu !== null && !(menu instanceof Menu)) {
      return Promise.reject(new TypeError("Expected a Menu instance or null."));
    }
    const previous = bindingQueues.get(operation) ?? Promise.resolve();
    const commit = async () => {
      if (menu) {
        await bindInstance(menu, operation);
        bindings.set(operation, menu);
      } else {
        await native(operation, { id: null });
        bindings.delete(operation);
      }
    };
    const pending = previous.then(commit);
    bindingQueues.set(operation, pending.catch(() => {}));
    return pending;
  }

  class Menu {
    #items;
    #id = `m-${++nextMenuId}`;
    #revision = 0;
    #size = 0;
    #session = 0;
    #popups = new Map();
    #closed = false;
    #queue = Promise.resolve();
    #dpiQuery;
    #onDpi = () => {
      this.#watchDpi();
      if ([...bindings.values()].includes(this)) this.prepare().catch(() => {});
    };

    constructor(template) {
      this.#items = makeTemplate(template);
    }

    static buildFromTemplate(template) {
      function expand(rows, depth = 0) {
        if (!Array.isArray(rows) || depth > 3) throw new TypeError("Invalid menu template.");
        return rows.map(row => {
          const submenu = row.submenu instanceof Menu ? exportItems(row.submenu.#items) : row.submenu;
          return { ...row, submenu: submenu ? expand(submenu, depth + 1) : undefined };
        });
      }
      return new Menu(expand(template));
    }

    get items() { return this.#items.map(viewOf); }

    getMenuItemById(id) {
      const match = itemById(this.#items, id);
      return match ? viewOf(match.item) : null;
    }

    #enqueue(operation) {
      const pending = this.#queue.then(operation);
      this.#queue = pending.catch(() => {});
      return pending;
    }

    #watchDpi() {
      this.#dpiQuery?.removeEventListener("change", this.#onDpi);
      this.#dpiQuery = globalThis.matchMedia?.(`(resolution: ${globalThis.devicePixelRatio || 1}dppx)`);
      this.#dpiQuery?.addEventListener("change", this.#onDpi, { once: true });
    }

    #assertOpen() {
      if (this.#closed) throw new Error("Menu has been disposed.");
    }

    #listen() {
      listen({ id: this.#id, receive: event => this.#receive(event) });
      if (!this.#dpiQuery) this.#watchDpi();
    }

    async #publish(items, force = false) {
      this.#assertOpen();
      requireMenuFeature("menu.prepare");
      const size = iconSize();
      if (!force && this.#size === size) return;
      const payload = await prepareIcons(items, size);
      this.#assertOpen();
      this.#listen();
      try {
        await native("menu.prepare", { id: this.#id, revision: this.#revision + 1, ...payload });
      } catch (error) {
        if (!this.#revision) unlisten(this.#id);
        throw error;
      }
      this.#items = items;
      this.#revision++;
      this.#size = size;
    }

    prepare() {
      return this.#enqueue(() => this.#publish(this.#items));
    }

    // Binding is serialized with updates and disposal on this menu instance.
    static #bind(menu, operation) {
      return menu.#enqueue(async () => {
        requireMenuFeature(operation);
        await menu.#publish(menu.#items);
        menu.#assertOpen();
        await native(operation, { id: menu.#id });
      });
    }

    static { bindInstance = (menu, operation) => Menu.#bind(menu, operation); }

    async update(template) {
      const items = Menu.buildFromTemplate(template).#items;
      return this.#enqueue(async () => {
        this.#assertOpen();
        if (this.#revision) await this.#publish(items, true);
        else this.#items = items;
      });
    }

    async popup(options = {}) {
      const { x, y, signal } = options;
      const position = x === undefined && y === undefined ? undefined
        : { x, y, dpr: globalThis.devicePixelRatio || 1 };
      if (position && (!Number.isFinite(x) || !Number.isFinite(y))) {
        throw new TypeError("Menu.popup requires both x and y.");
      }
      const { result } = await this.#enqueue(async () => {
        requireMenuFeature("menu.popup");
        this.#assertOpen();
        if (signal?.aborted) return { result: { type: "dismissed", reason: "aborted" } };
        await this.#publish(this.#items);
        this.#assertOpen();
        if (signal?.aborted) return { result: { type: "dismissed", reason: "aborted" } };
        const session = ++this.#session;
        let resolve;
        const result = new Promise(done => { resolve = done; });
        const abort = () => {
          if (this.#popups.size && [...this.#popups.keys()].at(-1) === session) {
            native("menu.closePopup", { id: this.#id }).catch(() => {});
          }
        };
        this.#popups.set(session, { resolve, items: this.#items, signal, abort });
        try {
          await native("menu.popup", { id: this.#id, session, position });
        } catch (error) {
          this.#popups.delete(session);
          throw error;
        }
        if (this.#popups.has(session)) {
          signal?.addEventListener("abort", abort, { once: true });
          if (signal?.aborted) abort();
        }
        return { result };
      });
      return result;
    }

    closePopup() {
      return this.#enqueue(async () => {
        if (this.#popups.size) await native("menu.closePopup", { id: this.#id });
      });
    }

    dispose() {
      if (this.#closed) return this.#queue;
      this.#closed = true;
      this.#dpiQuery?.removeEventListener("change", this.#onDpi);
      return this.#enqueue(async () => {
        try {
          if (this.#revision) await native("menu.dispose", { id: this.#id });
        } finally {
          for (const [operation, menu] of bindings) {
            if (menu === this) bindings.delete(operation);
          }
          for (const [session] of this.#popups) {
            this.#settle(session, { type: "dismissed", reason: "closed" });
          }
          unlisten(this.#id);
        }
      });
    }

    #selected(items, selection) {
      const match = itemById(items, selection.id);
      if (!match) return null;
      const { item, siblings } = match;
      const toggled = typeof selection.checked === "boolean";
      if (toggled) {
        if (item.type === "radio") {
          const index = siblings.indexOf(item);
          for (const step of [-1, 1]) {
            for (let i = index + step; siblings[i]?.type === "radio"; i += step) siblings[i].checked = false;
          }
        }
        item.checked = selection.checked;
        if (items === this.#items && !this.#closed) {
          this.#enqueue(() => this.#publish(this.#items, true)).catch(() => {});
        }
      }
      const result = viewOf(item);
      if (!this.#closed && !item.role && item.click) {
        Promise.resolve().then(() => {
          if (!this.#closed) return item.click(result);
        }).catch(error => console.error(error));
      }
      return result;
    }

    #settle(session, result) {
      const popup = this.#popups.get(session);
      if (!popup) return;
      this.#popups.delete(session);
      popup.signal?.removeEventListener("abort", popup.abort);
      if (result.type === "selected") {
        const item = this.#selected(popup.items, result.item);
        popup.resolve(item ? { type: "selected", item } : { type: "dismissed", reason: "cancelled" });
      } else {
        popup.resolve(popup.signal?.aborted ? { type: "dismissed", reason: "aborted" } : result);
      }
    }

    #receive(event) {
      if (event.type === "closed") this.#settle(event.session, event.result);
      if (!this.#closed && event.type === "select" && event.revision === this.#revision) {
        this.#selected(this.#items, event.item);
      }
    }
  }

  // Keep the per-client Menu constructor and the two receivers on the same transport.
  return { Menu, setMenu: menu => bind("window.setMenu", menu),
    setContextMenu: menu => bind("webview.setContextMenu", menu) };
}
