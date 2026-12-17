import { createMenuAPI } from "./menu.js";

const BRIDGE_VERSION = 2;

export class JadeViewError extends Error {
  constructor(code, message, details) {
    super(message);
    this.name = "JadeViewError";
    this.code = code;
    Object.assign(this, details);
  }
}

function runtimeTransport() {
  const bridge = globalThis.window?.__JADEVIEW_INTERNALS__;
  if (!bridge) {
    throw new JadeViewError("JADEVIEW_RUNTIME_UNAVAILABLE", "This API requires JadeView 3.3 or later.");
  }
  if (bridge.version !== BRIDGE_VERSION) {
    throw new JadeViewError(
      "JADEVIEW_BRIDGE_INCOMPATIBLE",
      `Unsupported JadeView bridge version ${bridge.version}. Expected ${BRIDGE_VERSION}.`,
      { runtimeVersion: bridge.runtimeVersion },
    );
  }
  return bridge;
}

function supportsFeature(transport, capability) {
  return transport.capabilities?.includes(capability) ?? false;
}

function requireFeature(transport, api, capability) {
  if (!supportsFeature(transport, capability)) {
    throw new JadeViewError(
      "JADEVIEW_UNSUPPORTED_FEATURE",
      `${api} requires the JadeView ${capability} capability.`,
      { api, capability, runtimeVersion: transport.runtimeVersion },
    );
  }
}

const EVENT_CAPABILITIES = new Map([
  ["jadeview:window-state-changed", "window.stateEvents"],
  ["jadeview:webview-navigation-changed", "webview.navigationEvents"],
  ["jadeview:menu", "menu.prepare"],
]);

function clientFor(transportForCall) {
  function invoke(command, payload, options) {
    try {
      return transportForCall().request(command, payload, options);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  async function invokeBatch(commands) {
    if (!Array.isArray(commands)) {
      throw new TypeError("[JadeView] Expected an array of commands.");
    }
    const requests = Array.from(commands);
    if (requests.some((item) => typeof item?.command !== "string" || !item.command)) {
      throw new TypeError("[JadeView] Each command must have a nonempty name.");
    }
    const results = new Array(requests.length);
    let next = 0;
    await Promise.all(Array.from({ length: Math.min(8, requests.length) }, async () => {
      while (next < requests.length) {
        const index = next++;
        const { command, payload, options } = requests[index];
        results[index] = await invoke(command, payload, options);
      }
    }));
    return results;
  }

  function on(name, callback) {
    if (EVENT_CAPABILITIES.has(name)) {
      const entry = name === "jadeview:window-state-changed" ? "JadeWindow.onStateChanged()"
        : name === "jadeview:menu" ? "Menu" : "WebContentsView.onNavigationChanged()";
      throw new TypeError("Use " + entry + " for this JadeView built-in event.");
    }
    return transportForCall().subscribe(name, callback);
  }

  function onFrontend(name, callback) {
    const capability = EVENT_CAPABILITIES.get(name);
    if (!capability) throw new TypeError("Unknown JadeView built-in event: " + name);
    const transport = transportForCall();
    requireFeature(transport, name, capability);
    if (typeof transport.subscribeFrontend !== "function") {
      throw new TypeError("The transport does not implement subscribeFrontend().");
    }
    return transport.subscribeFrontend(name, callback);
  }

  function supports(capability) {
    try {
      return supportsFeature(transportForCall(), capability);
    } catch {
      return false;
    }
  }

  function requestFeature(api, capability, command, payload) {
    try {
      const transport = transportForCall();
      requireFeature(transport, api, capability);
      return transport.request(command, payload);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  function openDialog(api, command, payload) {
    return requestFeature(api, "dialog", `jade_dialog_result_${command}`, payload);
  }

  function native(api, payload) {
    return requestFeature(api, api, `jade_api.${api}`, payload);
  }

  const { Menu, setMenu, setContextMenu } = createMenuAPI(native, onFrontend, (api) =>
    requireFeature(transportForCall(), api, api));

  return {
    Menu,
    jade: {
      runtime: {
        getInfo: () => native("runtime.getInfo"),
      },
      invoke, invokeBatch, on, supports,
      isAvailable: () => {
        try {
          return Boolean(transportForCall());
        } catch {
          return false;
        }
      },
    },
    JadeWindow: {
      setMenu,
      getState: () => native("window.getState"),
      setTitle: title => native("window.setTitle", { title }),
      minimize: () => native("window.minimize"),
      toggleMaximize: () => native("window.toggleMaximize"),
      maximize: () => native("window.maximize"),
      unmaximize: () => native("window.unmaximize"),
      setProgressBar: progress => native("window.setProgressBar", progress),
      close: () => native("window.close"),
      onStateChanged: callback => onFrontend("jadeview:window-state-changed", callback),
    },
    WebContentsView: {
      setContextMenu,
      onNavigationChanged: callback => onFrontend("jadeview:webview-navigation-changed", callback),
      getNavigationState: () => native("webview.getNavigationState"),
      goBack: () => native("webview.goBack"),
      goForward: () => native("webview.goForward"),
      reload: () => native("webview.reload"),
      setZoom: factor => native("webview.setZoom", { factor }),
    },
    dialog: {
      showOpenDialog: (options = {}) => openDialog("dialog.showOpenDialog", "show_open_dialog", options),
      showSaveDialog: (options = {}) => openDialog("dialog.showSaveDialog", "show_save_dialog", options),
      showMessageBox: (options = {}) => openDialog("dialog.showMessageBox", "show_message_box", options),
      showErrorBox: (title, content) =>
        openDialog("dialog.showErrorBox", "show_error_box", { title, content }).then(() => undefined),
    },
  };
}

export function createClient(transport) {
  return clientFor(() => transport);
}

export const { jade, JadeWindow, dialog, WebContentsView, Menu } =
  /* @__PURE__ */ clientFor(runtimeTransport);
