/** 执行安装操作。进度读取失败或仍在等待时，安装返回值仍可独立结束 */
export async function runWithProgress({ run, read, onProgress, onReadError, interval }) {
  let active = true;
  let timer;
  const poll = async () => {
    try {
      const snapshot = await read();
      if (!active) return;
      onProgress(snapshot);
    } catch (error) {
      if (active) onReadError(error);
      return;
    }
    timer = setTimeout(poll, interval);
  };
  timer = setTimeout(poll, interval);
  try {
    return await run();
  } finally {
    active = false;
    clearTimeout(timer);
  }
}
