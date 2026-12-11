import { Browser, Window } from "/wails/runtime.js";

export function minimiseWindow() {
  return Window.Minimise();
}

export function toggleMaximiseWindow() {
  return Window.ToggleMaximise();
}

export function closeWindow() {
  return Window.Close();
}

export async function openExternalURL(url) {
  const address = new URL(url);
  if (address.origin !== "https://www.sucaijun.com" || address.username || address.password) {
    throw new Error("不支持的官网链接");
  }
  return Browser.OpenURL(address.href);
}
