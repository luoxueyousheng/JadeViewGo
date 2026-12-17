const rasterCache = new Map();
const fontCache = new Map();
const SVG_NS = "http://www.w3.org/2000/svg";
const svgStyles = [
  "color", "fill", "fill-opacity", "fill-rule", "stroke", "stroke-width",
  "stroke-opacity", "stroke-linecap", "stroke-linejoin", "stroke-miterlimit",
  "stroke-dasharray", "stroke-dashoffset", "opacity", "stop-color", "stop-opacity",
  "clip-path", "clip-rule", "mask", "filter", "font-family", "font-size",
  "font-weight", "text-anchor", "dominant-baseline", "visibility", "display",
];

function cached(cache, key, load, limit) {
  if (cache.has(key)) return cache.get(key);
  const pending = Promise.resolve().then(load);
  cache.set(key, pending);
  pending.catch(() => { if (cache.get(key) === pending) cache.delete(key); });
  if (cache.size > limit) cache.delete(cache.keys().next().value);
  return pending;
}

function appUrl(input, image) {
  const url = new URL(input, document.baseURI);
  const page = new URL(document.URL);
  if (image && url.protocol === "data:" && /^data:image\/(svg\+xml|png|x-icon|vnd\.microsoft\.icon)[;,]/i.test(url.href)) {
    return url.href;
  }
  if (image && url.protocol === "blob:" && page.origin !== "null" && url.origin === page.origin) {
    return url.href;
  }
  if (url.protocol !== page.protocol || url.host !== page.host || !url.host || url.username || url.password) {
    throw new TypeError("Menu icons must belong to the current application.");
  }
  return url.href;
}

function snapshotSvg(svg) {
  if (svg?.localName !== "svg" || svg.namespaceURI !== SVG_NS) {
    throw new TypeError("Expected an SVGSVGElement.");
  }
  const copy = svg.cloneNode(true);
  const originals = [svg, ...svg.querySelectorAll("*")];
  const duplicates = [copy, ...copy.querySelectorAll("*")];
  if (svg.isConnected) {
    const page = svg.ownerDocument.defaultView;
    originals.forEach((element, index) => {
      if (element.namespaceURI !== SVG_NS) return;
      const style = page.getComputedStyle(element);
      for (const property of svgStyles) {
        if (index === 0 && (property === "display" || property === "visibility")) continue;
        const value = style.getPropertyValue(property);
        if (value) duplicates[index].style.setProperty(property, value);
      }
    });
  }
  copy.style.removeProperty("display");
  copy.style.removeProperty("visibility");
  copy.removeAttribute("display");
  copy.removeAttribute("visibility");
  // The copied SVG is decoded in image mode. Keep local fragment references usable.
  const base = svg.ownerDocument.URL.split("#")[0];
  const xml = new XMLSerializer().serializeToString(copy);
  return xml.replaceAll(`url(&quot;${base}#`, "url(&quot;#")
    .replaceAll(`url('${base}#`, "url('#")
    .replaceAll(`url(${base}#`, "url(#");
}

function base64(bytes) {
  if (typeof bytes.toBase64 === "function") return bytes.toBase64();
  let text = "";
  for (let i = 0; i < bytes.length; i += 0x4000) {
    text += String.fromCharCode(...bytes.subarray(i, i + 0x4000));
  }
  return btoa(text);
}

async function rasterize(source, size) {
  const objectUrl = typeof source === "string" ? null : URL.createObjectURL(source);
  try {
    const image = new Image();
    image.src = objectUrl ?? source;
    await image.decode();
    const canvas = document.createElement("canvas");
    canvas.width = size;
    canvas.height = size;
    const ratio = size / Math.max(image.naturalWidth, image.naturalHeight);
    const width = image.naturalWidth * ratio;
    const height = image.naturalHeight * ratio;
    canvas.getContext("2d").drawImage(image, (size - width) / 2, (size - height) / 2, width, height);
    const png = await new Promise(resolve => canvas.toBlob(resolve, "image/png"));
    return png ? base64(new Uint8Array(await png.arrayBuffer())) : undefined;
  } finally {
    if (objectUrl) URL.revokeObjectURL(objectUrl);
  }
}

function imageData(input, size) {
  if (typeof input === "string") {
    const url = appUrl(input, true);
    return cached(rasterCache, `${size}:${url}`, () => rasterize(url, size), 128);
  }
  const snapshot = snapshotSvg(input);
  return cached(rasterCache, `${size}:${snapshot}`,
    () => rasterize(new Blob([snapshot], { type: "image/svg+xml" }), size), 128);
}

function fontData(input) {
  const url = appUrl(input, false);
  return cached(fontCache, url, async () => {
    const response = await fetch(url, { mode: "same-origin", redirect: "error" });
    if (!response.ok) return undefined;
    const bytes = new Uint8Array(await response.arrayBuffer());
    return bytes.length <= 512 * 1024 ? base64(bytes) : undefined;
  }, 8);
}

export async function prepareIcons(items, size) {
  const assets = [];
  const indices = new Map();
  const addAsset = (data) => {
    if (!data) return undefined;
    if (!indices.has(data)) {
      indices.set(data, assets.length);
      assets.push(data);
    }
    return indices.get(data);
  };
  async function prepare(icon) {
    if (!icon) return undefined;
    if (icon.type !== "glyph") return { image: addAsset(await imageData(icon, size)) };
    const fallback = async () => icon.fallback ? imageData(icon.fallback, size) : undefined;
    const [font, image] = await Promise.all([
      Promise.resolve().then(() => icon.fontSrc ? fontData(icon.fontSrc) : undefined).catch(() => undefined),
      fallback().catch(() => undefined),
    ]);
    return {
      image: addAsset(image),
      codePoint: icon.fontSrc && !font ? undefined : icon.codePoint,
      font: addAsset(font),
    };
  }
  async function serialize(item) {
    const { icon, click, checked, enabled, visible, children, type, ...rest } = item;
    const [compiledIcon, compiledChildren] = await Promise.all([
      Promise.resolve().then(() => prepare(icon)).catch(() => undefined),
      Promise.all(children.filter(child => child.visible).map(serialize)),
    ]);
    return { ...rest, kind: ["normal", "submenu", "separator", "checkbox", "radio"].indexOf(type),
      flags: (enabled ? 0 : 1) | (checked ? 2 : 0), icon: compiledIcon, children: compiledChildren };
  }
  const visible = items.filter(item => item.visible);
  return { items: await Promise.all(visible.map(serialize)), assets };
}
