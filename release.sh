#!/bin/bash

# Swallowpaste 发布工具 (Go + NSGo 版)
# 参考 beta 分支 release.sh 适配：nsgo build 代替 cargo build，
# 版本号来源从 Cargo.toml 改为 nsgo.yaml，产物口径统一为
# swallowpaste-v{版本}-{平台}.dmg（macOS）。

set -e

# 配置
get_remote_info() {
    local remote_info
    remote_info=$(git remote -v 2>/dev/null | head -1)
    if [ -z "$remote_info" ]; then
        return 1
    fi
    echo "$remote_info" | sed -E 's/.*github\.com[:/]([^ ]+\/[^.]+).*/\1/' | awk '{print $1}'
}

REPO_NAME="${RELEASE_REPO_NAME:-$(get_remote_info || echo "thking/Swallowpaste")}"

# 版本号权威来源：nsgo.yaml 的 version 字段
# 注意：BSD sed 的 -E 不支持 \s，必须用 [[:space:]]（否则版本号带 "version: " 前缀）
get_app_version() {
    local yaml
    yaml="$(dirname "${BASH_SOURCE[0]}")/nsgo.yaml"
    grep -m1 '^version:' "$yaml" 2>/dev/null | \
        sed -E 's/.*:[[:space:]]*([0-9]+\.[0-9]+\.[0-9]+).*/\1/' || echo "0.1.0"
}

# 发布时回写版本号到 nsgo.yaml：保证构建注入的应用版本与 GitHub 发布 tag 同步
set_app_version() {
    local version="$1"
    local yaml
    yaml="$(dirname "${BASH_SOURCE[0]}")/nsgo.yaml"
    sed -i '' -E "s/^(version:[[:space:]]*)[0-9]+\.[0-9]+\.[0-9]+/\\1${version}/" "$yaml"
}

# 颜色输出
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

echo_info()    { echo -e "${BLUE}[INFO]${NC} $1"; }
echo_success() { echo -e "${GREEN}[SUCCESS]${NC} $1"; }
echo_error()   { echo -e "${RED}[ERROR]${NC} $1"; }
echo_warning() { echo -e "${YELLOW}[WARNING]${NC} $1"; }

check_git_status() {
    if ! git rev-parse --git-dir > /dev/null 2>&1; then
        echo_error "当前目录不是 Git 仓库"
        exit 1
    fi
}

get_latest_release() {
    curl -s "https://api.github.com/repos/$REPO_NAME/releases/latest" 2>/dev/null | \
        grep '"tag_name"' | sed -E 's/.*"([^"]+)".*/\1/' || echo ""
}

get_current_version() {
    git tag --sort=-version:refname 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -1 || echo "v0.0.0"
}

# ─── 提交并推送代码 ───
push_to_github() {
    echo ""
    echo "=== 提交代码到 GitHub ==="
    echo ""

    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        exit 1
    fi
    echo_info "检测到远程仓库: $remote_name"

    current_branch=$(git branch --show-current)
    if [ "$current_branch" != "main" ]; then
        echo_warning "当前不在 main 分支 (当前: $current_branch)"
        read -p "是否切换到 main 分支? (y/n): " confirm
        if [ "$confirm" = "y" ] || [ "$confirm" = "Y" ]; then
            if ! git show-ref --verify --quiet refs/heads/main; then
                echo_error "本地不存在 main 分支，无法切换"
                return 1
            fi
            if ! git checkout main; then
                echo_error "切换到 main 分支失败"
                return 1
            fi
            echo_info "同步本地 main 到远程 main..."
            if ! git pull --ff-only "$remote_name" main; then
                echo_error "本地 main 与远程 main 已分叉，请手动处理"
                return 1
            fi
        else
            echo_info "继续在当前分支操作"
        fi
    fi
    current_branch=$(git branch --show-current)

    echo_info "拉取远程最新代码..."
    if ! git fetch "$remote_name" --prune; then
        echo_error "git fetch 失败，请检查网络连接"
        return 1
    fi

    echo ""
    echo_info "当前更改:"
    git status --short

    echo ""
    if [ -z "$(git status --porcelain 2>/dev/null)" ]; then
        ahead=$(git rev-list --count "refs/remotes/$remote_name/$current_branch..$current_branch" 2>/dev/null || echo 0)
        if [ "$ahead" -gt 0 ]; then
            echo_info "工作区无新更改，但本地有 $ahead 个未推送提交，执行推送..."
        fi
        if ! git push "$remote_name" "$current_branch"; then
            echo_error "推送失败，请先执行 git pull 同步"
            return 1
        fi
        if [ "$ahead" -gt 0 ]; then
            echo_success "代码已成功推送到 GitHub!"
        else
            echo_info "没有需要提交的更改，本地与远程已同步"
        fi
        return 0
    fi

    echo ""
    read -p "输入提交信息 (留空使用默认): " commit_msg
    if [ -z "$commit_msg" ]; then
        commit_msg="Update: $(date '+%Y-%m-%d %H:%M:%S')"
    fi

    echo ""
    echo_info "执行: git add . && git commit -m '$commit_msg'"
    git add .
    if ! git commit -m "$commit_msg"; then
        echo_error "git commit 失败"
        return 1
    fi

    echo ""
    echo_info "推送到 $remote_name/$current_branch..."
    if ! git push "$remote_name" "$current_branch"; then
        echo_error "推送失败，请先执行 git pull"
        return 1
    fi

    echo_success "代码已成功推送到 GitHub!"
}

# ─── 发布正式版 ───
create_release() {
    echo ""
    echo "=== 创建新版本 ==="
    echo ""

    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        exit 1
    fi
    echo_info "检测到远程仓库: $remote_name"

    echo_info "拉取远程 main 最新状态..."
    if ! git fetch "$remote_name" main --prune; then
        echo_error "git fetch 失败"
        return 1
    fi
    if ! git show-ref --verify --quiet "refs/remotes/$remote_name/main"; then
        echo_error "远程仓库无 main 分支，无法发布正式版"
        return 1
    fi

    # 发布仅针对远程 main（tag 基于远程 main），不要求本地当前分支为 main：
    # 版本回写稍后经临时 worktree 在 origin/main 上提交，不依赖本地分支状态
    current_version=$(get_current_version)
    echo_info "当前版本: $current_version"

    commit_count=$(git rev-list --count "$remote_name/main" 2>/dev/null || echo "0")
    echo_info "提交次数: $commit_count"

    if [[ "$current_version" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
        major="${BASH_REMATCH[1]}"
        minor="${BASH_REMATCH[2]}"
        patch="${BASH_REMATCH[3]}"
        recommended_version="v${major}.${minor}.$((patch + 1))"
    else
        app_version=$(get_app_version)
        recommended_version="v${app_version}"
    fi

    echo ""
    echo_info "推荐版本号: $recommended_version"
    echo ""
    read -p "输入新版本号 (留空使用推荐版本号 $recommended_version): " new_version

    if [ -z "$new_version" ]; then
        new_version="$recommended_version"
    else
        if [[ "$new_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            new_version="v$new_version"
        elif ! [[ "$new_version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            echo_error "版本号格式错误，请使用 *.*.* 格式"
            exit 1
        fi
    fi

    echo_info "创建版本: $new_version"

    if git tag | grep -q "^${new_version}$"; then
        echo_warning "版本 $new_version 已存在"
        read -p "是否删除旧 tag 并重新发布? (y/n): " confirm
        if [ "$confirm" = "y" ] || [ "$confirm" = "Y" ]; then
            git tag -d "$new_version" 2>/dev/null && echo_info "已删除本地 tag: $new_version"
            git push "$remote_name" --delete "$new_version" 2>/dev/null && echo_info "已删除远程 tag: $new_version" || echo_warning "远程 tag 可能不存在"
        else
            echo_info "已取消发布"
            return
        fi
    fi

    echo ""
    # 工作区其他未提交改动不会进入本次发布的 tag，提前提示避免发布内容缺失
    if [ -n "$(git status --porcelain)" ]; then
        echo_warning "工作区有未提交改动，它们不会被包含在本次发布的 tag 中:"
        git status --short
        echo ""
    fi

    # 回写 nsgo.yaml 版本号（去掉 tag 的 v 前缀）：经临时 worktree 在 origin/main 上
    # 提交推送——本地在任意分支（go/beta 等）、有未提交改动均可安全发布
    bare_version="${new_version#v}"
    tmpdir=$(mktemp -d)
    if ! git worktree add --detach "$tmpdir" "$remote_name/main" >/dev/null 2>&1; then
        echo_error "创建临时 worktree 失败，无法回写版本号"
        return 1
    fi
    # 直接 sed 改 worktree 内的 nsgo.yaml（set_app_version 固定改主工作区文件，此处不适用）
    sed -i '' -E "s/^(version:[[:space:]]*)[0-9]+\.[0-9]+\.[0-9]+/\\1${bare_version}/" "$tmpdir/nsgo.yaml"
    if ! git -C "$tmpdir" diff --quiet -- nsgo.yaml; then
        echo_info "回写 nsgo.yaml 版本号: $bare_version（提交到远程 main）"
        git -C "$tmpdir" add nsgo.yaml
        git -C "$tmpdir" commit -m "chore: bump version to $bare_version"
        if ! git -C "$tmpdir" push "$remote_name" HEAD:main; then
            echo_error "版本回写提交推送失败，请检查远程仓库权限"
            git worktree remove --force "$tmpdir" 2>/dev/null || true
            rm -rf "$tmpdir"
            return 1
        fi
        # 刷新远程引用，保证 tag 基于含新版本号的 main
        git fetch "$remote_name" main --prune
    fi
    git worktree remove --force "$tmpdir" 2>/dev/null || true
    rm -rf "$tmpdir"

    echo_info "创建 tag: $new_version（基于远程 main）"
    git tag "$new_version" "$remote_name/main"

    echo ""
    echo_info "推送 tag 到 GitHub..."
    git push "$remote_name" "$new_version"

    echo_success "已创建版本 $new_version 并推送!"
    echo ""
    # 发布变化内容已由 release workflow（release.yml Build release body 步骤）生成，
    # 写入 GitHub Releases 页面正文，本地不再重复展示
    echo_info "tag 推送完成后，若仓库已配置 GitHub Actions 将自动开始构建"
    echo_info "查看构建进度: https://github.com/$REPO_NAME/actions"
}

# ─── 发布测试版 ───
create_beta_release() {
    echo ""
    echo "=== 发布测试版（指定分支） ==="
    echo ""

    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        return 1
    fi
    echo_info "检测到远程仓库: $remote_name"

    read -p "输入发布分支 (留空使用 beta): " branch
    if [ -z "$branch" ]; then
        branch="beta"
    fi
    if ! git show-ref --verify --quiet "refs/heads/$branch"; then
        echo_error "本地未找到分支: $branch"
        return 1
    fi

    echo_info "拉取远程最新代码..."
    # 显式带 --tags：CI 在远程打的最新版 tag 本地可能缺失，缺了会基于旧版本号推荐
    if ! git fetch "$remote_name" --tags --prune; then
        echo_error "git fetch 失败"
        return 1
    fi
    if git rev-parse --verify -q "refs/remotes/$remote_name/$branch" >/dev/null; then
        local_head=$(git rev-parse "$branch")
        remote_head=$(git rev-parse "refs/remotes/$remote_name/$branch")
        if [ "$local_head" != "$remote_head" ]; then
            echo_error "本地 $branch 与远程不一致，请先同步后再发布"
            return 1
        fi
    else
        echo_warning "远程不存在分支 ${branch}，将基于本地 $branch 发布"
    fi

    # 测试版基于最新正式版 +1 推荐（与操作 2 的 patch+1 口径一致）：v0.1.15 → v0.1.16-beta.N
    base_tag=$(get_current_version)
    if [[ "$base_tag" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
        base_version="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))"
    else
        base_version=$(get_app_version)
        echo_warning "无正式版本 tag，回退 nsgo.yaml 版本: $base_version"
    fi

    max_n=$(git tag --list "v${base_version}-beta.*" 2>/dev/null | sed -E 's/.*-beta\.([0-9]+)$/\1/' | sort -n | tail -1)
    if [ -z "$max_n" ]; then
        max_n=0
    fi
    recommended_tag="v${base_version}-beta.$((max_n + 1))"

    echo ""
    echo_info "推荐测试版 tag: $recommended_tag"
    echo ""
    read -p "输入测试版 tag (留空使用推荐): " new_tag
    if [ -z "$new_tag" ]; then
        new_tag="$recommended_tag"
    fi

    if ! [[ "$new_tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-beta\.[0-9]+$ ]]; then
        echo_error "tag 格式错误，请使用 v*.*.*-beta.N 格式 (如 v0.1.0-beta.1)"
        return 1
    fi

    if git tag | grep -q "^${new_tag}$"; then
        echo_error "本地已存在 tag: ${new_tag}，请换一个序号"
        return 1
    fi
    if git ls-remote --tags "$remote_name" "refs/tags/${new_tag}" | grep -q "refs/tags/${new_tag}$"; then
        echo_error "远程已存在 tag: ${new_tag}，请换一个序号"
        return 1
    fi

    tag_commit=$(git rev-parse --short "$branch")
    echo ""
    echo_info "将基于 $branch 的提交 $tag_commit 创建测试版 tag: $new_tag"
    read -p "确认发布? (y/n): " confirm
    if [ "$confirm" != "y" ] && [ "$confirm" != "Y" ]; then
        echo_info "已取消发布"
        return
    fi

    echo ""
    echo_info "创建 tag: $new_tag"
    git tag "$new_tag" "$branch"

    echo ""
    echo_info "推送测试版 tag 到 GitHub..."
    if ! git push "$remote_name" "$new_tag"; then
        echo_error "推送失败，可手动执行: git push $remote_name $new_tag"
        return 1
    fi

    echo_success "已创建测试版 $new_tag 并推送!"
    echo ""
    # 显示本次发布包含的提交变化（上一个版本 tag → 当前 beta tag）：
    # 同一 beta 系列取上一个 beta（如 v0.1.16-beta.5 → beta.6），系列首个回退上一个正式版
    local prev_tag base
    base="${new_tag%-beta.*}"
    # 不限制 --merged：发布 tag 打在 main 上，开发分支与其无祖先关系，--merged 会把
    # v0.1.3..v0.1.16 全排除、错误回退到很早的 v0.1.2
    prev_tag=$(git tag --sort=-version:refname 2>/dev/null | grep -E "^${base//./\\.}-beta\.[0-9]+$" | grep -v "^${new_tag}$" | head -1)
    if [ -z "$prev_tag" ]; then
        # 系列首个：取版本号严格低于当前基线的最近正式版（如 v0.1.17-beta.1 → v0.1.16）
        prev_tag=$(git tag --sort=-version:refname 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | awk -v base="$base" '
            function ver(s,   a) { sub(/^v/, "", s); split(s, a, "."); return a[1] * 1000000 + a[2] * 1000 + a[3] }
            ver($0) < ver(base) { print; exit }')
    fi
    if [ -n "$prev_tag" ]; then
        echo "=== 本次测试版变化（$prev_tag → $new_tag）==="
        echo ""
        git log --oneline --no-decorate "${prev_tag}..${new_tag}" 2>/dev/null || echo_info "无法获取提交日志"
        echo ""
        echo_info "共 $(git rev-list --count "${prev_tag}..${new_tag}" 2>/dev/null || echo '?') 个提交"
    else
        echo_info "首次发布，无历史版本对比"
    fi
    echo ""
    echo_info "GitHub Actions 将自动构建，产物标记为 Pre-release"
    echo_info "查看构建进度: https://github.com/$REPO_NAME/actions"
}

# ─── 下载最新版本 ───
download_latest() {
    echo ""
    echo "=== 下载最新版本 ==="
    echo ""

    echo_info "正在获取最新版本信息..."

    if command -v gh &> /dev/null && gh auth status &> /dev/null; then
        latest_info=$(gh release view --repo "$REPO_NAME" --json tagName,url 2>/dev/null || echo "")
        latest_version=$(echo "$latest_info" | grep -o '"tagName"[[:space:]]*:[[:space:]]*"[^"]*"' | cut -d'"' -f4)
    fi

    if [ -z "$latest_version" ]; then
        latest_version=$(get_latest_release)
    fi

    if [ -z "$latest_version" ]; then
        echo_error "无法获取最新版本"
        exit 1
    fi

    echo_info "最新版本: $latest_version"

    echo ""
    echo_info "可用下载包:"
    if command -v gh &> /dev/null && gh auth status &> /dev/null; then
        assets=$(gh release view "$latest_version" --repo "$REPO_NAME" --json assets -q '.assets[] | .name' 2>/dev/null || echo "")
        if [ -n "$assets" ]; then
            echo "$assets" | while read -r asset; do
                echo "  - $asset"
            done
        fi
    fi

    echo ""
    echo_info "下载链接: https://github.com/$REPO_NAME/releases/tag/$latest_version"

    echo ""
    echo_info "下载 macOS universal（双架构合一 dmg，唯一发布产物）"
    platform="macos_universal"; local_ext="dmg"

    asset_file="swallowpaste-${latest_version}-${platform}.${local_ext}"

    echo ""
    read -p "确认下载? (y/n): " confirm
    if [ "$confirm" != "y" ] && [ "$confirm" != "Y" ]; then
        echo_info "已取消"
        return
    fi

    cd ~/Downloads
    echo_info "开始下载..."

    download_url=""
    if command -v gh &> /dev/null && gh auth status &> /dev/null; then
        download_url=$(gh release view "$latest_version" --repo "$REPO_NAME" --json assets -q ".assets[] | select(.name == \"$asset_file\") | .url" 2>/dev/null || echo "")
    fi

    if [ -z "$download_url" ]; then
        download_url="https://github.com/$REPO_NAME/releases/download/${latest_version}/${asset_file}"
    fi

    curl -L -o "${asset_file}" "$download_url" 2>&1

    echo_success "下载完成: ~/Downloads/${asset_file}"
}

# ─── 清除 GitHub Actions ───
clean_actions() {
    echo ""
    echo "=== 清除 GitHub Actions ==="
    echo ""
    echo "  1. 清除失败的 Actions"
    echo "  2. 清除所有 Actions"
    echo "  0. 返回"
    echo ""
    read -p "请选择: " sub_choice

    case $sub_choice in
        1) clean_failed_actions ;;
        2) clean_all_actions ;;
        0) return ;;
        *) echo_error "无效选择" ;;
    esac
}

clean_failed_actions() {
    echo ""
    if ! command -v gh &> /dev/null; then
        echo_error "需要安装 GitHub CLI: brew install gh"
        exit 1
    fi
    if ! gh auth status &> /dev/null; then
        echo_error "未登录 GitHub: gh auth login"
        exit 1
    fi

    echo_info "获取失败的 Actions 运行..."
    failed_runs=$(gh run list --repo "$REPO_NAME" --status failure --json databaseId,workflowName --jq '.[] | "\(.databaseId) \(.workflowName)"' 2>/dev/null)

    if [ -z "$failed_runs" ]; then
        echo_info "没有失败的 Actions 运行"
        return
    fi

    echo ""
    echo_info "找到以下失败的运行:"
    echo "$failed_runs" | while read -r id name; do
        echo "  - [$id] $name"
    done

    echo ""
    read -p "确认删除所有失败运行? (y/n): " confirm
    if [ "$confirm" = "y" ] || [ "$confirm" = "Y" ]; then
        echo ""
        echo_info "正在删除..."
        echo "$failed_runs" | while read -r id name; do
            gh run delete "$id" --repo "$REPO_NAME" 2>/dev/null && echo_success "已删除: $name ($id)" || echo_error "删除失败: $id"
        done
        echo_success "清理完成!"
    else
        echo_info "已取消"
    fi
}

clean_all_actions() {
    echo ""
    if ! command -v gh &> /dev/null; then
        echo_error "需要安装 GitHub CLI: brew install gh"
        exit 1
    fi
    if ! gh auth status &> /dev/null; then
        echo_error "未登录 GitHub: gh auth login"
        exit 1
    fi

    echo_warning "此操作将删除所有 Actions 运行记录！"
    echo ""
    read -p "确认删除所有 Actions? (y/n): " confirm
    if [ "$confirm" != "y" ] && [ "$confirm" != "Y" ]; then
        echo_info "已取消"
        return
    fi

    echo ""
    echo_info "获取所有 Actions 运行..."
    all_runs=$(gh run list --repo "$REPO_NAME" --json databaseId --jq '.[] | .databaseId' 2>/dev/null)

    if [ -z "$all_runs" ]; then
        echo_info "没有 Actions 运行"
        return
    fi

    echo_info "正在删除..."
    deleted=0
    failed=0
    for id in $all_runs; do
        if gh run delete "$id" --repo "$REPO_NAME" 2>/dev/null; then
            ((deleted++)) || true
        else
            ((failed++)) || true
        fi
    done
    echo_success "已删除: $deleted 个, 失败: $failed 个"
}

# ─── 删除 tag ───
delete_tag() {
    echo ""
    echo "=== 删除 Tag ==="
    echo ""
    echo "  1. 删除指定 Tag"
    echo "  2. 删除所有 Tags"
    echo "  0. 返回"
    echo ""
    read -p "请选择: " sub_choice

    case $sub_choice in
        1) delete_single_tag ;;
        2) delete_all_tags ;;
        0) return ;;
        *) echo_error "无效选择" ;;
    esac
}

delete_single_tag() {
    echo ""
    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        exit 1
    fi

    echo_info "本地 Tags:"
    git tag --sort=-version:refname | head -10

    echo ""
    read -p "输入要删除的 tag 名称 (如 v0.1.0): " tag_name

    if [ -z "$tag_name" ]; then
        echo_error "请输入 tag 名称"
        exit 1
    fi

    if ! git tag | grep -q "^${tag_name}$"; then
        echo_error "本地未找到 tag: $tag_name"
        exit 1
    fi

    echo ""
    read -p "确认删除本地 tag '$tag_name'? (y/n): " confirm
    if [ "$confirm" = "y" ] || [ "$confirm" = "Y" ]; then
        git tag -d "$tag_name"
        echo_success "已删除本地 tag: $tag_name"
    fi

    echo ""
    read -p "同时删除远程 tag '$tag_name'? (y/n): " confirm
    if [ "$confirm" = "y" ] || [ "$confirm" = "Y" ]; then
        git push "$remote_name" --delete "$tag_name" 2>/dev/null && echo_success "已删除远程 tag: $tag_name" || echo_warning "远程 tag 可能不存在"
    fi
}

delete_all_tags() {
    echo ""
    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        exit 1
    fi

    local_tags=$(git tag --sort=-version:refname 2>/dev/null)
    if [ -z "$local_tags" ]; then
        echo_info "没有本地 Tags"
        return
    fi

    echo_info "本地 Tags:"
    echo "$local_tags" | head -10
    echo ""

    echo_warning "此操作将删除所有本地和远程 Tags！"
    echo ""
    read -p "确认删除所有 Tags? (y/n): " confirm
    if [ "$confirm" != "y" ] && [ "$confirm" != "Y" ]; then
        echo_info "已取消"
        return
    fi

    echo ""
    echo_info "正在删除本地 Tags..."
    deleted_local=0
    for tag in $local_tags; do
        if git tag -d "$tag" 2>/dev/null; then
            ((deleted_local++)) || true
        fi
    done
    echo_success "已删除本地 Tags: $deleted_local 个"

    echo_info "正在删除远程 Tags..."
    deleted_remote=0
    failed_remote=0
    for tag in $local_tags; do
        if git push "$remote_name" --delete "$tag" 2>/dev/null; then
            ((deleted_remote++)) || true
        else
            ((failed_remote++)) || true
        fi
    done
    echo_success "已删除远程 Tags: $deleted_remote 个, 失败: $failed_remote 个"
}

# ─── 重新触发最新版本的 GitHub Actions ───
rerun_latest_action() {
    echo ""
    echo "=== 重新触发最新版本的 GitHub Actions ==="
    echo ""

    if ! command -v gh &> /dev/null; then
        echo_error "需要安装 GitHub CLI: brew install gh"
        exit 1
    fi
    if ! gh auth status &> /dev/null; then
        echo_error "未登录 GitHub: gh auth login"
        exit 1
    fi

    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        exit 1
    fi
    echo_info "检测到远程仓库: $remote_name"

    echo_info "获取最新版本 tag..."
    latest_tag=$(git tag --sort=-version:refname 2>/dev/null | head -1)

    if [ -z "$latest_tag" ]; then
        echo_error "未找到任何 tag"
        exit 1
    fi

    echo_info "最新版本: $latest_tag"
    echo ""
    read -p "确认重新触发 $latest_tag 的构建? (y/n): " confirm

    if [ "$confirm" != "y" ] && [ "$confirm" != "Y" ]; then
        echo_info "已取消"
        return
    fi

    echo ""
    echo_info "删除远程 tag..."
    git push "$remote_name" --delete "$latest_tag" 2>/dev/null || echo_warning "远程 tag 可能不存在"

    echo_info "重新推送 tag: $latest_tag"
    git push "$remote_name" "$latest_tag"

    echo_success "已重新触发 GitHub Actions!"
    echo_info "查看构建进度: https://github.com/$REPO_NAME/actions"
}

# ─── 推送分支内容到远程 main ───
# 分支相对远程 main 的提交列表（合并前展示与合并信息共用）
branch_commit_list() {
    git log --oneline --no-decorate "refs/remotes/$1/main..$2" 2>/dev/null | sed 's/^/- /'
}

push_branch_to_main() {
    echo ""
    echo "=== 推送分支内容到远程 main 分支 ==="
    echo ""

    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        return 1
    fi

    # 推送源分支可自定义，留空默认 beta
    read -p "输入推送分支 (留空使用 beta): " branch
    if [ -z "$branch" ]; then
        branch="beta"
    fi
    if ! git show-ref --verify --quiet "refs/heads/$branch"; then
        echo_error "本地未找到分支: $branch"
        return 1
    fi

    if [ -n "$(git status --porcelain 2>/dev/null)" ]; then
        echo_error "工作区有未提交的更改，请先提交或暂存"
        git status --short
        return 1
    fi

    echo_info "拉取远程最新代码..."
    if ! git fetch "$remote_name" --prune; then
        echo_error "git fetch 失败"
        return 1
    fi

    # 场景 1: 远程 main 不存在 → 推送分支首建
    if ! git rev-parse --verify -q "refs/remotes/$remote_name/main" >/dev/null; then
        echo_info "远程 main 不存在，推送 $branch 首建..."
        if git push "$remote_name" "$branch:main"; then
            echo_success "远程 main 已创建并同步到 $branch!"
            return 0
        fi
        echo_error "推送 main 失败"
        return 1
    fi

    # 场景 2: 分支已被远程 main 包含
    if git merge-base --is-ancestor "$branch" "refs/remotes/$remote_name/main"; then
        echo_info "远程 main 已包含 $branch 全部提交，无需合并"
        return 0
    fi

    # 场景 3: fast-forward
    if git merge-base --is-ancestor "refs/remotes/$remote_name/main" "$branch"; then
        echo_info "远程 main 落后于 $branch，fast-forward 推送..."
        commits=$(branch_commit_list "$remote_name" "$branch")
        if [ -n "$commits" ]; then
            echo_info "本次同步到 main 的提交:"
            echo "$commits"
        fi
        if git push "$remote_name" "$branch:main"; then
            echo_success "远程 main 已同步到 $branch!"
            return 0
        fi
        echo_error "fast-forward 推送失败"
        return 1
    fi

    # 场景 4: 分叉 → GitHub API 合并
    if command -v gh &> /dev/null && gh auth status &> /dev/null && [[ "$REPO_NAME" == */* ]]; then
        echo_info "同步本地 $branch 到远程 $branch..."
        if ! git push "$remote_name" "$branch"; then
            echo_error "推送 $branch 失败，请先同步 $branch 分支"
            return 1
        fi
        echo_info "分支已分叉，调用 GitHub API 远程合并 $branch -> main..."
        # 合并提交信息=分支提交列表：main 上的合并记录保留本次更新内容，发布时可查看
        branch_log=$(branch_commit_list "$remote_name" "$branch")
        merge_msg="Merge branch '$branch' into main"
        if [ -n "$branch_log" ]; then
            echo_info "本次将合并到 main 的提交:"
            echo "$branch_log"
            merge_msg="Merge branch '$branch' into main

本次合并包含的提交:
$branch_log"
        fi
        if merge_output=$(gh api -X POST "repos/$REPO_NAME/merges" -f base=main -f head="$branch" -f commit_message="$merge_msg" 2>&1); then
            echo_success "GitHub API 远程合并完成: $branch 已合并到 main!"
            return 0
        fi
        if echo "$merge_output" | grep -qi "conflict"; then
            echo_error "远程合并存在冲突，请在本地手动处理"
            return 1
        fi
        echo_error "GitHub API 合并失败: $merge_output"
        return 1
    fi

    echo_error "分支已分叉且未安装 GitHub CLI: brew install gh && gh auth login"
    return 1
}

# ─── 组装 .app 并打 dmg ───
# 用法：make_macos_dmg <项目根> <二进制路径> <版本(v前缀)> <平台标识>
make_macos_dmg() {
    local root="$1" bin="$2" version="$3" platform="$4"
    local staging app dmg_root icon_src
    staging=$(mktemp -d)
    app="$staging/Swallowpaste.app"
    dmg_root="$staging/dmg-root"
    icon_src="$root/assets/app-icon.icns"
    mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$dmg_root/.background" "$root/dist"
    cp "$bin" "$app/Contents/MacOS/swallowpaste"
    sed "s/__VERSION__/${version#v}/g" "$root/packaging/macos/Info.plist" > "$app/Contents/Info.plist"
    # 复制应用图标到 Resources（Info.plist 中 CFBundleIconFile=app-icon）
    if [ -f "$icon_src" ]; then
        cp "$icon_src" "$app/Contents/Resources/app-icon.icns"
    fi
    cp -R "$app" "$dmg_root/"
    ln -s /Applications "$dmg_root/Applications"
    # 拖拽安装箭头背景图（Finder 窗口 640x420：app 左 / Applications 右 / 中间白色箭头）
    local bg_src="$root/assets/dmg-background.png"
    if [ -f "$bg_src" ]; then
        cp "$bg_src" "$dmg_root/.background/background.png"
    fi

    local dmg_path="$root/dist/swallowpaste-${version}-${platform}.dmg"
    local rw_dmg="$staging/rw.dmg"
    # 挂载点用默认 /Volumes（Finder 写 .DS_Store 对临时目录下的挂载点不可靠）
    local mnt="/Volumes/Swallowpaste"
    # 同名卷残留防御：占用 /Volumes/Swallowpaste 的旧卷先卸载（否则挂载点被编号为 Swallowpaste 2/3，后续路径全部错位）
    if [ -d "$mnt" ]; then
        local occupied_dev
        occupied_dev=$(diskutil info "$mnt" 2>/dev/null | awk '/Device Node/{print $NF}')
        if [ -n "$occupied_dev" ]; then
            echo_info "检测到同名卷残留挂载（$occupied_dev），先卸载"
            hdiutil detach "$occupied_dev" -force -quiet 2>/dev/null || true
        else
            rmdir "$mnt" 2>/dev/null || true
        fi
    fi

    # 步骤1: 创建可读写 DMG
    hdiutil create -ov -volname Swallowpaste -fs HFS+ \
        -srcfolder "$dmg_root" -format UDRW "$rw_dmg" > /dev/null 2>&1

    # 步骤2: 挂载可读写 DMG，写入卷标图标与拖拽安装窗口布局
    local attach_out mounted_dev=""
    attach_out=$(hdiutil attach "$rw_dmg" -nobrowse -noautoopen 2>&1)
    # 提取设备节点（可能有前导空格）
    mounted_dev=$(echo "$attach_out" | grep '^/dev/' | sed 's/^[[:space:]]*//' | awk '{print $1}')
    if [ -n "$mounted_dev" ]; then
        # 写入卷标图标
        if [ -f "$icon_src" ]; then
            cp "$icon_src" "$mnt/.VolumeIcon.icns"
            # 设置卷的自定义图标属性
            if command -v SetFile &> /dev/null; then
                SetFile -a C "$mnt" 2>/dev/null || true
                SetFile -a V "$mnt/.VolumeIcon.icns" 2>/dev/null || true
            fi
        fi
        # Finder 窗口布局：app 左 / Applications 右 / 640x420 窗口 + 拖拽箭头背景图。
        # 背景用 POSIX file 引用（Finder 字面引用 .background 隐藏目录会报 -10006）；
        # 窗口尺寸用 bounds（set size 属性在新 macOS 不可设，报 -10006）。
        # AppleScript 失败不阻断打包，仅无布局。
        if [ -f "$mnt/.background/background.png" ]; then
            osascript <<OSA >/dev/null 2>&1 || true
tell application "Finder"
	tell disk "Swallowpaste"
		open
		delay 0.5
		set current view of container window to icon view
		set theViewOptions to the icon view options of container window
		set arrangement of theViewOptions to not arranged
		set icon size of theViewOptions to 96
		set background picture of theViewOptions to (POSIX file "$mnt/.background/background.png")
		set position of item "Swallowpaste.app" of container window to {140, 200}
		set position of item "Applications" of container window to {505, 200}
		set bounds of container window to {300, 150, 940, 570}
		close
	end tell
end tell
OSA
            # 等待 Finder 把窗口布局写入卷内 .DS_Store，避免卸载丢布局
            sleep 3
        fi
    fi

    # 步骤3: 卸载（确保完全弹出后才转换）
    if [ -n "$mounted_dev" ]; then
        hdiutil detach "$mounted_dev" -force -quiet 2>/dev/null || true
    fi
    # 再次确保卸载
    hdiutil detach "$mnt" -force -quiet 2>/dev/null || true
    # 等待设备释放
    sleep 1

    # 步骤4: 转换为压缩只读 DMG（ULMO/LZMA：比 UDZO/zlib 小约 25%，
    # universal dmg 16MB→12MB；需 macOS 10.15+，需用户确认后采用）
    hdiutil convert "$rw_dmg" -ov -format ULMO -o "$dmg_path" > /dev/null 2>&1

    # 步骤5: 为最终 DMG 文件本身设置自定义图标属性
    if [ -f "$icon_src" ] && command -v SetFile &> /dev/null; then
        SetFile -a C "$dmg_path" 2>/dev/null || true
    fi

    rm -rf "$staging" 2>/dev/null || true
}

# ─── 为已有 DMG 文件设置自定义图标属性 ───
# 用法：set_dmg_icon <dmg路径> <icns路径>
# nsgo build 生成的 DMG 内部已包含 .VolumeIcon.icns（卷标图标），
# 但 DMG 文件本身在 Finder 中仍显示为白色磁盘。
# 此函数挂载可读写镜像→写入卷标属性→重新压缩→设置文件属性。
set_dmg_icon() {
    local dmg="$1" icon="$2"
    [ -f "$dmg" ] || return 1
    [ -f "$icon" ] || return 1
    command -v SetFile &> /dev/null || return 1

    local tmpdir rw_dmg mnt
    tmpdir=$(mktemp -d)
    rw_dmg="$tmpdir/rw.dmg"
    mnt="$tmpdir/mnt"
    mkdir -p "$mnt"

    # 步骤1: 转换为可读写格式
    if ! hdiutil convert "$dmg" -ov -format UDRW -o "$rw_dmg" > /dev/null 2>&1; then
        rm -rf "$tmpdir"
        return 1
    fi

    # 步骤2: 挂载可读写 DMG
    local attach_out dev_node
    attach_out=$(hdiutil attach "$rw_dmg" -mountpoint "$mnt" -nobrowse 2>&1)
    dev_node=$(echo "$attach_out" | grep '^/dev/' | sed 's/^[[:space:]]*//' | awk '{print $1}')
    if [ -z "$dev_node" ]; then
        rm -rf "$tmpdir"
        return 1
    fi

    # 步骤3: 写入卷标图标并设置属性
    cp "$icon" "$mnt/.VolumeIcon.icns"
    SetFile -a C "$mnt" 2>/dev/null || true
    SetFile -a V "$mnt/.VolumeIcon.icns" 2>/dev/null || true

    # 步骤4: 卸载（强制弹出）
    hdiutil detach "$dev_node" -force -quiet 2>/dev/null || true
    # 如果仍有残留挂载，再次尝试卸载
    hdiutil detach "$mnt" -force -quiet 2>/dev/null || true

    # 步骤5: 重新压缩回 ULMO（与发布产物格式一致，覆盖原文件）
    hdiutil convert "$rw_dmg" -ov -format ULMO -o "$dmg" > /dev/null 2>&1 || true

    # 步骤6: 设置 DMG 文件本身的自定义图标属性
    SetFile -a C "$dmg" 2>/dev/null || true

    rm -rf "$tmpdir" 2>/dev/null || true
}

# ─── Windows 安装器打包 ───
# 用 NSIS 标准向导打安装器（packaging/windows-setup.nsi），与 CI（release.yml）口径一致：
#   nsgo build -skip-installers windows -target windows_x64,windows_arm64
#   → makensis -DAPPVERSION/FILEVERSION/EXEFILE/APPICON/OUTFILE → setup.exe + sha256
#
# 与 CI 的差异：CI 在 Windows 上跑，路径须经 cygpath 转 Windows 格式（MSYS 不转 POSIX 路径）；
# 本地在 macOS 上跑，makensis 直接吃 POSIX 绝对路径即可。
# NSIS 的相对路径以**脚本所在目录**为基准，故所有路径一律传绝对路径。
make_windows_installers() {
    local root="$1" version_in="$2"
    local arch nsis icon nsi
    # 产物目录名用无 v 前缀的版本号（nsgo build 的口径）：swallowpaste-0.1.2-windows_x64
    local version="${version_in#v}"
    nsis="$(command -v makensis || true)"
    if [ -z "$nsis" ]; then
        echo_error "未找到 makensis（NSIS）：brew install nsis"
        return 1
    fi
    icon="$root/assets/app-icon.ico"
    nsi="$root/packaging/windows-setup.nsi"
    if [ ! -f "$icon" ]; then
        echo_error "缺少图标: $icon"
        return 1
    fi
    if [ ! -f "$nsi" ]; then
        echo_error "缺少 NSIS 脚本: $nsi"
        return 1
    fi

    # 四段数字版本号（写入安装器文件属性）；不可解析时留空跳过
    local fv
    fv=$(printf '%s' "$version" | sed -n 's/^\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\).*/\1.0/p')

    for arch in x64 arm64; do
        local dir="$root/dist/swallowpaste-${version}-windows_${arch}"
        local exe="$dir/swallowpaste.exe"
        if [ ! -f "$exe" ]; then
            echo_error "未找到 $exe"
            find "$root/dist" -name "swallowpaste.exe" 2>/dev/null | head -5
            return 1
        fi
        local out="$root/dist/swallowpaste-${version}-windows-${arch}-setup.exe"
        # 第三方声明文件（存在才打包）；bash 3.2 的空数组会展开成空串参数，故用字符串+条件展开
        local notices_arg=""
        if [ -f "$dir/THIRD_PARTY_NOTICES.txt" ]; then
            notices_arg="-DNOTICESFILE=$dir/THIRD_PARTY_NOTICES.txt"
        fi
        echo_info "构建 NSIS 安装器 ($arch): $(basename "$out")"
        # -DAPPVERSION 显示用；-DFILEVERSION 仅在可解析为数字时传
        if ! "$nsis" -V2 \
            -DAPPVERSION="$version" \
            ${fv:+-DFILEVERSION="$fv"} \
            ${notices_arg:+"$notices_arg"} \
            -DAPPICON="$icon" \
            -DEXEFILE="$exe" \
            -DOUTFILE="$out" \
            "$nsi"; then
            echo_error "NSIS 打包失败 ($arch)"
            return 1
        fi
        # sha256 校验文件（与 CI 产物口径一致）
        shasum -a 256 "$out" | awk '{print $1 "  " $2}' > "$out.sha256"
        echo_success "已生成: $(basename "$out")"
    done
}

# ─── 本地快速测试部署 ───
# 构建本机架构 → 关闭旧应用 → 替换 /Applications/Swallowpaste.app → 启动
# 用途：小步迭代后一键部署，省去手动卸载→拷贝→启动
deploy_test() {
    echo ""
    echo "=== 本地快速测试部署 ==="
    echo ""

    if [ "$(uname)" != "Darwin" ]; then
        echo_error "仅支持 macOS"
        return 1
    fi

    local root
    root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

    echo_info "Step 1: 构建本机架构..."
    if ! (cd "$root" && nsgo build 2>&1); then
        echo_error "nsgo build 失败"
        return 1
    fi

    # 清理 dist 下其它版本的残留产物：nsgo build 只产当前版本目录，历史版本残留
    # 会让按目录序的 find 命中旧 .app——部署旧图标/旧二进制（r63 新图标未生效即此因）
    local version
    version="$(get_app_version)"
    find "$root/dist" -maxdepth 1 -name "swallowpaste-*" -type d \
        ! -name "swallowpaste-${version}-*" -exec rm -rf {} + 2>/dev/null || true

    # 定位 build 产出的 .app：优先精确匹配当前版本目录，兜底按结构 find
    local app_src
    app_src="$root/dist/swallowpaste-${version}-macos_arm64/swallowpaste.app"
    if [ ! -d "$app_src" ]; then
        app_src=$(find "$root/dist" -path "*macos_arm64*/swallowpaste.app" -type d 2>/dev/null | head -1)
        if [ -z "$app_src" ]; then
            # 兜底：任何架构都可以，取第一个
            app_src=$(find "$root/dist" -path "*/swallowpaste.app" -type d 2>/dev/null | head -1)
        fi
    fi
    if [ -z "$app_src" ]; then
        echo_error "未找到构建产物 .app，检查 dist/ 目录"
        find "$root/dist" -type d -name "*.app" 2>/dev/null | head -5
        return 1
    fi
    echo_info "构建产物: $app_src"

    local app_name="Swallowpaste.app"
    local app_dst="/Applications/$app_name"

    echo ""
    echo_info "Step 2: 关闭正在运行的 Swallowpaste..."
    # 先优雅退出，等 2 秒，再强制 kill
    if pgrep -f "$app_name" >/dev/null 2>&1 || pgrep -x "swallowpaste" >/dev/null 2>&1; then
        osascript -e 'tell application "Swallowpaste" to quit' 2>/dev/null || true
        sleep 2
        # 仍在就 killall
        if pgrep -f "$app_name" >/dev/null 2>&1 || pgrep -x "swallowpaste" >/dev/null 2>&1; then
            killall -9 Swallowpaste 2>/dev/null || true
            sleep 1
        fi
        echo_success "已关闭"
    else
        echo_info "Swallowpaste 未在运行"
    fi

    echo ""
    echo_info "Step 3: 替换 /Applications/$app_name ..."
    # ditto 覆盖（保留权限/符号链接/资源结构，macOS 官方推荐替代 cp 的方式）
    if [ -d "$app_dst" ]; then
        rm -rf "$app_dst" 2>/dev/null || {
            echo_warning "无法删除旧 App，尝试 sudo..."
            sudo rm -rf "$app_dst" || {
                echo_error "sudo 也无法删除 /Applications/$app_name"
                return 1
            }
        }
    fi
    if ! ditto "$app_src" "$app_dst"; then
        echo_error "ditto 复制失败"
        return 1
    fi
    echo_success "已替换: $app_dst"

    echo ""
    echo_info "Step 4: 启动新版本..."
    open -a "Swallowpaste" 2>/dev/null || {
        echo_warning "open 失败，可能首次运行需要用户手动打开"
    }

    echo ""
    echo_success "✓ 部署完成！"
}

# ─── 本地构建发布产物 ───
# nsgo build 产物在 dist/ 下，查找可执行文件后打包为 dmg
build_local() {
    echo ""
    echo "=== 本地构建发布产物 (dist/) ==="
    echo ""
    echo "  1. macOS universal（arm64 + amd64 lipo 合一，唯一发布产物）"
    echo "  2. Windows 安装器（x64 + arm64，NSIS 标准向导，与 CI 同口径）"
    echo "  0. 返回"
    read -p "请选择: " sub_choice

    local root
    root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    local version
    version="v$(get_app_version)"

    local platform

    # 瘦身配置已统一写入 nsgo.yaml build.ldflags: ["-s", "-w"]
    # GOFLAGS=-trimpath 通过环境变量或 release_tags 统一注入
    nsgo_build() { GOFLAGS=-trimpath nsgo build "$@"; }

    case $sub_choice in
        1)
            platform="macos_universal"
            echo_info "构建 macOS universal（nsgo build arm64 + x64, lipo 合并）..."

            # 清理旧产物，避免 find 取到错误架构的二进制
            rm -rf "$root/dist/swallowpaste-"*"-macos_arm64" "$root/dist/swallowpaste-"*"-macos_x64"

            echo_info "构建 arm64..."
            if ! (cd "$root" && nsgo_build --target macos_arm64 2>&1); then
                echo_error "arm64 构建失败"
                return 1
            fi
            # 精确匹配 arm64 目录下的二进制（不依赖 find 排序）
            local arm64_bin
            arm64_bin=$(find "$root/dist" -path "*macos_arm64*/MacOS/swallowpaste" -type f 2>/dev/null | head -1)
            if [ -z "$arm64_bin" ]; then
                arm64_bin=$(find "$root/dist" -path "*macos_arm64*" -name "swallowpaste" -type f 2>/dev/null | head -1)
            fi
            if [ -z "$arm64_bin" ]; then
                echo_error "未找到 arm64 构建产物"
                find "$root/dist" -type f -name "swallowpaste" 2>/dev/null | head -5
                return 1
            fi
            echo_info "arm64 二进制: $arm64_bin"
            file "$arm64_bin"
            cp "$arm64_bin" /tmp/swallowpaste-arm64

            echo_info "构建 x64..."
            if ! (cd "$root" && nsgo_build --target macos_x64 2>&1); then
                echo_error "x64 构建失败"
                rm -f /tmp/swallowpaste-arm64
                return 1
            fi
            # 精确匹配 x64 目录下的二进制
            local amd64_bin
            amd64_bin=$(find "$root/dist" -path "*macos_x64*/MacOS/swallowpaste" -type f 2>/dev/null | head -1)
            if [ -z "$amd64_bin" ]; then
                amd64_bin=$(find "$root/dist" -path "*macos_x64*" -name "swallowpaste" -type f 2>/dev/null | head -1)
            fi
            if [ -z "$amd64_bin" ]; then
                echo_error "未找到 x64 构建产物"
                find "$root/dist" -type f -name "swallowpaste" 2>/dev/null | head -5
                rm -f /tmp/swallowpaste-arm64
                return 1
            fi
            echo_info "x64 二进制: $amd64_bin"
            file "$amd64_bin"

            local fat_bin
            fat_bin=$(mktemp -t swallowpaste-universal)
            echo_info "lipo 合并 arm64 + x64..."
            if ! lipo -create /tmp/swallowpaste-arm64 "$amd64_bin" -output "$fat_bin"; then
                echo_error "lipo 合并失败"
                rm -f /tmp/swallowpaste-arm64 "$fat_bin"
                return 1
            fi
            rm -f /tmp/swallowpaste-arm64
            echo_info "universal 二进制架构:"
            lipo -archs "$fat_bin"

            make_macos_dmg "$root" "$fat_bin" "$version" "$platform"
            rm -f "$fat_bin"
            ;;
        2)
            platform="windows"
            echo_info "构建 Windows x64 + arm64（交叉编译，产物在 dist/）..."
            # 清理旧产物，避免取到错误架构的二进制
            rm -rf "$root/dist/swallowpaste-"*"-windows_x64" "$root/dist/swallowpaste-"*"-windows_arm64"
            # 跳过 nsgo 自带的单对话框安装器，改用 NSIS 标准向导（与 CI 同口径）
            if ! (cd "$root" && nsgo_build -skip-installers windows -target windows_x64,windows_arm64 2>&1); then
                echo_error "Windows 构建失败"
                return 1
            fi
            if ! make_windows_installers "$root" "$version"; then
                return 1
            fi
            ;;
        0)
            return 0
            ;;
        *)
            echo_error "无效选择"
            return 1
            ;;
    esac

    echo_success "产物已就绪:"
    if [ "$platform" = "windows" ]; then
        ls -lh "$root/dist/swallowpaste-${version}-windows-"* 2>/dev/null | awk '{print "  " $5 "\t" $9}'
    else
        ls -lh "$root/dist/swallowpaste-${version}-${platform}"* 2>/dev/null | awk '{print "  " $5 "\t" $9}'
    fi
}

# ─── 主菜单 ───
show_menu() {
    echo ""
    echo "╔══════════════════════════════════════════════════╗"
    echo "║         Swallowpaste 发布工具 v1.0              ║"
    echo "║         (Go + NSGo)                             ║"
    echo "╠══════════════════════════════════════════════════╣"
    echo "║  1. 提交代码到 GitHub (main 分支)                ║"
    echo "║  2. 发布新版本 (创建 tag 触发 GitHub Actions)    ║"
    echo "║  3. 下载最新版本                                ║"
    echo "║  4. 清除 Actions                               ║"
    echo "║  5. 删除 Tag                                   ║"
    echo "║  6. 重新触发最新版本 GitHub Actions            ║"
    echo "║  7. 推送分支到远程 main (默认 beta)             ║"
    echo "║  8. 发布测试版 (指定分支, 默认 beta)             ║"
    echo "║  9. 本地构建发布产物 (dist/)                     ║"
    echo "║ 10. 本地快速测试部署 (构建→替换→启动)           ║"
    echo "║  0. 退出                                         ║"
    echo "╚══════════════════════════════════════════════════╝"
    echo ""
}

# ─── 主程序 ───
main() {
    check_git_status

    while true; do
        show_menu
        read -p "请选择操作 (0-10): " choice

        case $choice in
            1) push_to_github ;;
            2) create_release ;;
            3) download_latest ;;
            4) clean_actions ;;
            5) delete_tag ;;
            6) rerun_latest_action ;;
            7) push_branch_to_main ;;
            8) create_beta_release ;;
            9) build_local ;;
            10) deploy_test ;;
            0) echo_info "再见!"; exit 0 ;;
            *) echo_error "无效选择，请输入 0-10" ;;
        esac

        echo ""
        read -p "按 Enter 继续..." dummy
    done
}

# 仅在直接执行时进入交互主循环；被 source（测试）时不启动
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
    main
fi
