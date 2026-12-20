@{
    # 以下三项来自 Partner Center：应用 → 产品管理 → 产品标识（Product identity）。
    # 必须与商店分配的值完全一致，否则提交时包会被拒绝。
    IdentityName         = 'whyun.tmin'
    Publisher            = 'CN=48325D51-0D86-4D4C-811F-9CFEA8D3F947'
    PublisherDisplayName = 'whyun'

    # 在 Partner Center 保留的应用名称（已保留“替明”和“tmin”）。
    DisplayName          = '替明'

    # 商店要求第四段（修订号）为 0；每次提交需递增前三段之一。CI 会按 tag 覆盖此值。
    Version              = '1.0.0.0'
}
