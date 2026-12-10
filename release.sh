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
get_app_version() {
    local yaml
    yaml="$(dirname "${BASH_SOURCE[0]}")/nsgo.yaml"
    grep -m1 '^version:' "$yaml" 2>/dev/null | \
        sed -E 's/.*:\s*([0-9]+\.[0-9]+\.[0-9]+).*/\1/' || echo "0.1.0"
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
    echo_info "创建 tag: $new_version（基于远程 main）"
    git tag "$new_version" "$remote_name/main"

    echo ""
    echo_info "推送 tag 到 GitHub..."
    git push "$remote_name" "$new_version"

    echo_success "已创建版本 $new_version 并推送!"
    echo ""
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
    if ! git fetch "$remote_name" --prune; then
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

    base_tag=$(git tag --merged "$branch" --sort=-version:refname 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -1)
    if [ -n "$base_tag" ]; then
        base_version="${base_tag#v}"
    else
        base_version=$(get_app_version)
        echo_warning "分支 $branch 无正式版本 tag，回退 nsgo.yaml 版本: $base_version"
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
    echo "选择下载平台:"
    echo "  1. macOS Apple Silicon (dmg)"
    echo "  2. macOS universal（双架构合一 dmg）"
    read -p "请选择 (1-2): " download_type

    case $download_type in
        1) platform="macos_arm64"; local_ext="dmg" ;;
        2) platform="macos_universal"; local_ext="dmg" ;;
        *) echo_error "无效选择"; exit 1 ;;
    esac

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

# ─── 推送 beta 到远程 main ───
merge_beta_to_main() {
    echo ""
    echo "=== 推送 beta 内容到远程 main 分支 ==="
    echo ""

    remote_name=$(git remote 2>/dev/null | head -1)
    if [ -z "$remote_name" ]; then
        echo_error "未找到远程仓库"
        return 1
    fi

    if ! git show-ref --verify --quiet refs/heads/beta; then
        echo_error "本地未找到 beta 分支"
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

    # 场景 1: 远程 main 不存在 → 推送 beta 首建
    if ! git rev-parse --verify -q "refs/remotes/$remote_name/main" >/dev/null; then
        echo_info "远程 main 不存在，推送 beta 首建..."
        if git push "$remote_name" beta:main; then
            echo_success "远程 main 已创建并同步到 beta!"
            return 0
        fi
        echo_error "推送 main 失败"
        return 1
    fi

    # 场景 2: beta 已被远程 main 包含
    if git merge-base --is-ancestor beta "refs/remotes/$remote_name/main"; then
        echo_info "远程 main 已包含 beta 全部提交，无需合并"
        return 0
    fi

    # 场景 3: fast-forward
    if git merge-base --is-ancestor "refs/remotes/$remote_name/main" beta; then
        echo_info "远程 main 落后于 beta，fast-forward 推送..."
        if git push "$remote_name" beta:main; then
            echo_success "远程 main 已同步到 beta!"
            return 0
        fi
        echo_error "fast-forward 推送失败"
        return 1
    fi

    # 场景 4: 分叉 → GitHub API 合并
    if command -v gh &> /dev/null && gh auth status &> /dev/null && [[ "$REPO_NAME" == */* ]]; then
        echo_info "同步本地 beta 到远程 beta..."
        if ! git push "$remote_name" beta; then
            echo_error "推送 beta 失败，请先同步 beta 分支"
            return 1
        fi
        echo_info "分支已分叉，调用 GitHub API 远程合并 beta -> main..."
        if merge_output=$(gh api -X POST "repos/$REPO_NAME/merges" -f base=main -f head=beta 2>&1); then
            echo_success "GitHub API 远程合并完成: beta 已合并到 main!"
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
    local staging app dmg_root
    staging=$(mktemp -d)
    app="$staging/Swallowpaste.app"
    dmg_root="$staging/dmg-root"
    mkdir -p "$app/Contents/MacOS" "$dmg_root" "$root/dist"
    cp "$bin" "$app/Contents/MacOS/swallowpaste"
    sed "s/__VERSION__/${version#v}/g" "$root/packaging/macos/Info.plist" > "$app/Contents/Info.plist"
    cp -R "$app" "$dmg_root/"
    ln -s /Applications "$dmg_root/Applications"
    hdiutil create -volname Swallowpaste -srcfolder "$dmg_root" -ov -format UDZO \
        "$root/dist/swallowpaste-${version}-${platform}.dmg" > /dev/null
    rm -rf "$staging"
}

# ─── 本地构建发布产物 ───
# nsgo build 产物在 dist/ 下，查找可执行文件后打包为 dmg
build_local() {
    echo ""
    echo "=== 本地构建发布产物 (dist/) ==="
    echo ""
    echo "  1. 当前架构（nsgo build）"
    if [ "$(uname)" = "Darwin" ]; then
        echo "  2. macOS universal（arm64 + amd64 lipo 合一）"
    fi
    echo "  0. 返回"
    read -p "请选择: " sub_choice

    local root
    root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    local version
    version="v$(get_app_version)"

    local platform
    case $sub_choice in
        1)
            platform="macos_arm64"
            echo_info "构建当前架构: $platform"
            echo_info "执行: nsgo build"
            if ! (cd "$root" && nsgo build 2>&1); then
                echo_error "nsgo build 失败"
                return 1
            fi
            local bin_path
            bin_path=$(find "$root/dist" -name "swallowpaste" -type f 2>/dev/null | head -1)
            if [ -z "$bin_path" ]; then
                bin_path=$(find "$root/dist" -path "*/MacOS/swallowpaste" -type f 2>/dev/null | head -1)
            fi
            if [ -z "$bin_path" ]; then
                echo_error "未找到构建产物，dist/ 目录内容:"
                find "$root/dist" -type f 2>/dev/null | head -10
                return 1
            fi
            if [ "$(uname)" = "Darwin" ]; then
                make_macos_dmg "$root" "$bin_path" "$version" "$platform"
            else
                cp "$bin_path" "$root/dist/swallowpaste-${version}-${platform}"
            fi
            ;;
        2)
            if [ "$(uname)" != "Darwin" ]; then
                echo_error "无效选择"
                return 1
            fi
            platform="macos_universal"
            echo_info "构建 macOS universal（nsgo build arm64 + amd64, lipo 合并）..."

            echo_info "构建 arm64..."
            if ! (cd "$root" && nsgo build --target macos_arm64 2>&1); then
                echo_error "arm64 构建失败"
                return 1
            fi
            local arm64_bin
            arm64_bin=$(find "$root/dist" -name "swallowpaste" -type f 2>/dev/null | head -1)
            if [ -z "$arm64_bin" ]; then
                arm64_bin=$(find "$root/dist" -path "*/MacOS/swallowpaste" -type f 2>/dev/null | head -1)
            fi
            if [ -z "$arm64_bin" ]; then
                echo_error "未找到 arm64 构建产物"
                return 1
            fi
            cp "$arm64_bin" /tmp/swallowpaste-arm64

            echo_info "构建 amd64..."
            if ! (cd "$root" && nsgo build --target macos_amd64 2>&1); then
                echo_error "amd64 构建失败"
                return 1
            fi
            local amd64_bin
            amd64_bin=$(find "$root/dist" -name "swallowpaste" -type f 2>/dev/null | head -1)
            if [ -z "$amd64_bin" ]; then
                amd64_bin=$(find "$root/dist" -path "*/MacOS/swallowpaste" -type f 2>/dev/null | head -1)
            fi
            if [ -z "$amd64_bin" ]; then
                echo_error "未找到 amd64 构建产物"
                return 1
            fi

            local fat_bin
            fat_bin=$(mktemp -t swallowpaste-universal)
            lipo -create /tmp/swallowpaste-arm64 "$amd64_bin" -output "$fat_bin"
            rm -f /tmp/swallowpaste-arm64

            make_macos_dmg "$root" "$fat_bin" "$version" "$platform"
            rm -f "$fat_bin"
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
    ls -lh "$root/dist/swallowpaste-${version}-${platform}"* 2>/dev/null | awk '{print "  " $5 "\t" $9}'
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
    echo "║  7. 推送 beta 内容到远程 main 分支               ║"
    echo "║  8. 发布测试版 (指定分支, 默认 beta)             ║"
    echo "║  9. 本地构建发布产物 (dist/)                     ║"
    echo "║  0. 退出                                         ║"
    echo "╚══════════════════════════════════════════════════╝"
    echo ""
}

# ─── 主程序 ───
main() {
    check_git_status

    while true; do
        show_menu
        read -p "请选择操作 (0-9): " choice

        case $choice in
            1) push_to_github ;;
            2) create_release ;;
            3) download_latest ;;
            4) clean_actions ;;
            5) delete_tag ;;
            6) rerun_latest_action ;;
            7) merge_beta_to_main ;;
            8) create_beta_release ;;
            9) build_local ;;
            0) echo_info "再见!"; exit 0 ;;
            *) echo_error "无效选择，请输入 0-9" ;;
        esac

        echo ""
        read -p "按 Enter 继续..." dummy
    done
}

# 仅在直接执行时进入交互主循环；被 source（测试）时不启动
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
    main
fi
