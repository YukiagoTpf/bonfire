import type { PairInput } from "./bridge";

export function parseInvite(input: string): PairInput {
  const url = new URL(input.trim());
  if (url.protocol !== "bonfire:" || url.hostname !== "kindle" || (url.pathname !== "" && url.pathname !== "/") ||
      url.port || url.username || url.password || url.hash) throw new Error("请选择 Firelink 的设备配对二维码");
  const params = url.searchParams;
  const address = params.get("hub");
  const code = params.get("code");
  const pin = params.get("pin") ?? "";
  if (!address || !code || params.getAll("hub").length !== 1 || params.getAll("code").length !== 1 ||
      params.getAll("pin").length > 1) throw new Error("配对链接不完整");
  return { address, code, pin };
}

export async function readInvite(file: File) {
  if (file.size > 8 * 1024 * 1024 || !["image/png", "image/jpeg", "image/webp"].includes(file.type)) {
    throw new Error("请选择 8 MB 以内的 PNG、JPEG 或 WebP 二维码");
  }
  const [{ default: jsQR }, image] = await Promise.all([import("jsqr"), createImageBitmap(file)]);
  try {
    const scale = Math.min(1, 2048 / Math.max(image.width, image.height));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.floor(image.width * scale));
    canvas.height = Math.max(1, Math.floor(image.height * scale));
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("无法打开二维码图片");
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height);
    const code = jsQR(pixels.data, pixels.width, pixels.height);
    if (!code) throw new Error("图片里没有找到二维码");
    return parseInvite(code.data);
  } finally {
    image.close();
  }
}
