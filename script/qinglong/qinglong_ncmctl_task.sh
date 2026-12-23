#!/usr/bin/env bash

# Copyright (c) 2024-2026 chaunsin
# SPDX-License-Identifier: MIT

# name: ncmctl一键任务执行
# cron: 0 10 * * *

########################################################################
# 注意:                                                                 #
#  1.需要提前安装`ncmctl`可执行文件                                        #
#  2.执行前需要保证登录状态,也就是走完登录流程                                #
#  3.已完成的任务，或不再需要执行的任务则建议关闭相应的任务，避免风控被风控。      #
#########################################################################

set -e

# 是否开启每日签到任务,默认开启
NCMCTL_QINGLONG_SIGN=${NCMCTL_QINGLONG_SIGN:-true}
# 每日签到任务是否自动领取奖励，默认关闭
NCMCTL_QINGLONG_SIGN_AUTOMATIC=${NCMCTL_QINGLONG_SIGN_AUTOMATIC:-false}
# 是否开启刷歌功能，默认关闭
NCMCTL_QINGLONG_SCROBBLE=${NCMCTL_QINGLONG_SCROBBLE:-false}
# 是否开启音乐合伙人签到功能，默认开启
NCMCTL_QINGLONG_PARTNER=${NCMCTL_QINGLONG_PARTNER:-true}
# 是否开启每日推歌挑战，默认关闭
NCMCTL_QINGLONG_SHARE=${NCMCTL_QINGLONG_SHARE:-false}
# 是否开启乐迷团每日任务，默认关闭
NCMCTL_QINGLONG_FANSGROUP=${NCMCTL_QINGLONG_FANSGROUP:-false}
# 是否开启云贝任务，默认关闭（包含签到、领奖、互动、公开发布动态等副作用）
NCMCTL_QINGLONG_YUNBEI=${NCMCTL_QINGLONG_YUNBEI:-false}
# 云贝任务标识（逗号分隔，如 sign,claim,reserve），留空执行全部支持的任务
# 合法标识可通过 ncmctl yunbei --help 查看
NCMCTL_QINGLONG_YUNBEI_TASKS=${NCMCTL_QINGLONG_YUNBEI_TASKS:-}
# 云贝任务是否删除本次创建的公开动态，默认关闭
NCMCTL_QINGLONG_YUNBEI_DELETE=${NCMCTL_QINGLONG_YUNBEI_DELETE:-false}

# 将变量值转换为小写
to_lower() {
  echo "$1" | tr '[:upper:]' '[:lower:]'
}

# 执行每日签到任务
if [[ "$(to_lower "${NCMCTL_QINGLONG_SIGN}")" == "true" ]]; then
  echo ">>> 执行每日签到任务 <<<"
  ncmctl sign "--automatic=$(to_lower "${NCMCTL_QINGLONG_SIGN_AUTOMATIC}")"
  echo "--- 执行每日签到任务完成 ---"
fi

# 执行刷歌任务,注意如果已经刷到了满级则需要关闭此功能，不然会出现封号风险。
if [[ "$(to_lower "${NCMCTL_QINGLONG_SCROBBLE}")" == "true" ]]; then
  echo ">>> 执行刷歌任务 <<<"
  ncmctl scrobble
  echo "--- 执行刷歌任务完成 ---"
fi

# 执行音乐合伙人签到任务,注意如果有没有此功能权限则设置为false，不然会出现错误。
if [[ "$(to_lower "${NCMCTL_QINGLONG_PARTNER}")" == "true" ]]; then
  echo ">>> 执行音乐合伙人签到任务 <<<"
  ncmctl partner
  echo "--- 执行音乐合伙人签到任务完成 ---"
fi

# 执行每日推歌挑战，默认会抽奖并保留发布的公开动态。
if [[ "$(to_lower "${NCMCTL_QINGLONG_SHARE}")" == "true" ]]; then
  echo ">>> 执行每日推歌挑战 <<<"
  ncmctl share
  echo "--- 执行每日推歌挑战完成 ---"
fi

# 执行乐迷团每日任务，可能修改播放、红心、点赞和公开动态。
if [[ "$(to_lower "${NCMCTL_QINGLONG_FANSGROUP}")" == "true" ]]; then
  echo ">>> 执行乐迷团每日任务 <<<"
  ncmctl fansgroup
  echo "--- 执行乐迷团每日任务完成 ---"
fi

# 执行云贝任务，可能发布公开动态、点赞/关注/收藏或长时间播放；与 sign 的签到能力重叠（已完成的签到服务端会自动跳过）。
# 放在最后执行：任一云贝子任务失败或未确认时命令返回非零状态，避免 set -e 阻断前面的其他任务。
if [[ "$(to_lower "${NCMCTL_QINGLONG_YUNBEI}")" == "true" ]]; then
  echo ">>> 执行云贝任务 <<<"
  yunbei_args=()
  if [[ -n "${NCMCTL_QINGLONG_YUNBEI_TASKS}" ]]; then
    yunbei_args+=(--task "${NCMCTL_QINGLONG_YUNBEI_TASKS}")
  fi
  if [[ "$(to_lower "${NCMCTL_QINGLONG_YUNBEI_DELETE}")" == "true" ]]; then
    yunbei_args+=(--delete)
  fi
  ncmctl yunbei "${yunbei_args[@]}"
  echo "--- 执行云贝任务完成 ---"
fi
