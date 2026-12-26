// 存储副本删除失败（存储配置失效、远端不可达）的统一判定。
// 后端固定文案：图片删除「部分存储源删除失败，文件记录已保留，可稍后重试」，
// 存储源删除「部分文件副本删除失败，存储源已保留」。
export function isReplicaFailureMessage(message) {
  return /部分(存储源|文件副本)删除失败/.test(message || '');
}

export function isReplicaDeleteFailure(error) {
  return isReplicaFailureMessage(error?.message);
}
