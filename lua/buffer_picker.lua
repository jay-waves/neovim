local M = {}
local api = vim.api
local active

local function selected(s)
    return api.nvim_win_get_cursor(s.win)[1]
end

local function close(s)
    if s.closed then return end
    s.closed = true
    if active == s then active = nil end
    local win = api.nvim_get_current_win()
    local restore = win == s.prompt_win or win == s.win
    if restore then vim.cmd.stopinsert() end
    if s.group then api.nvim_del_augroup_by_id(s.group) end
    for _, id in ipairs({ s.prompt_win, s.win }) do
        if api.nvim_win_is_valid(id) then api.nvim_win_close(id, true) end
    end
    if restore and api.nvim_win_is_valid(s.origin) then
        api.nvim_set_current_win(s.origin)
    end
end

local function accept(s, index)
    local item = s.matches[index or selected(s)]
    if not item then return end
    close(s)
    if not api.nvim_win_is_valid(s.origin) then return end
    api.nvim_set_current_win(s.origin)
    if not api.nvim_buf_is_valid(item.bufnr) or not vim.bo[item.bufnr].buflisted then return end
    local ok, err = pcall(api.nvim_win_set_buf, s.origin, item.bufnr)
    if not ok then vim.notify(tostring(err), vim.log.levels.ERROR) end
end

local function picker_config(count)
    local columns = vim.o.columns
    local width = math.max(1, math.min(columns - 2, 80, math.max(40, math.floor(columns * 0.6))))
    local row = math.max(0, math.floor((vim.o.lines - 3) * 0.25))
    return {
        relative = "editor", border = "rounded", width = width,
        height = math.max(1, math.min(13, math.max(2, count + 1), vim.o.lines - row - 3)),
        row = row, col = math.max(0, math.floor((columns - width - 2) * 0.5)),
    }
end

local function layout(s)
    local cfg = picker_config(#s.matches)
    local row = cfg.row
    cfg.row, cfg.height = row + 3, math.max(1, cfg.height - 1)
    api.nvim_win_set_config(s.win, cfg)
    api.nvim_win_set_config(s.prompt_win, {
        relative = "editor", row = row, col = cfg.col,
        width = cfg.width, height = 1,
    })
end

local function draw(s)
    if s.closed then return end
    local lines = {}
    for _, item in ipairs(s.matches) do
        local valid = api.nvim_buf_is_valid(item.bufnr)
        lines[#lines + 1] = (item.bufnr == s.current and "> " or "  ")
            .. string.format("%-" .. s.id_width .. "s  ", tostring(item.bufnr))
            .. item.label
            .. (valid and vim.bo[item.bufnr].modified and " [+]" or "")
    end
    if #s.matches == 0 then lines[1] = "  No matches" end
    vim.bo[s.buf].modifiable = true
    api.nvim_buf_set_lines(s.buf, 0, -1, false, lines)
    vim.bo[s.buf].modifiable = false
end

local function collect_buffers(s)
    local infos = vim.fn.getbufinfo({ buflisted = 1 })
    -- Keep positions stable when switching files or reopening the picker.
    table.sort(infos, function(a, b) return a.bufnr < b.bufnr end)
    s.items, s.id_width = {}, 2
    for _, info in ipairs(infos) do
        s.id_width = math.max(s.id_width, #tostring(info.bufnr))
        local label = info.name == "" and "[No Name]"
            or vim.fn.fnamemodify(info.name, ":~:.")
        s.items[#s.items + 1] = {
            bufnr = info.bufnr, label = label:gsub("[%z\1-\31\127]", " "),
        }
    end
end

local function refresh(s)
    if s.closed then return end
    local query = table.concat(api.nvim_buf_get_lines(s.prompt, 0, -1, false), " ")
    -- Pasted multiline text must not turn the one-line search into an editor.
    if api.nvim_buf_line_count(s.prompt) > 1 then
        api.nvim_buf_set_lines(s.prompt, 0, -1, false, { query })
        api.nvim_win_set_cursor(s.prompt_win, { 1, #query })
    end
    s.items = vim.tbl_filter(function(item)
        return api.nvim_buf_is_valid(item.bufnr) and vim.bo[item.bufnr].buflisted
    end, s.items)
    local id = query:match("^(%d+)$")
    if query == "" then
        s.matches = s.items
    elseif id then
        s.matches = vim.tbl_filter(function(item)
            return item.bufnr == tonumber(id)
        end, s.items)
    else
        s.matches = vim.fn.matchfuzzy(s.items, query, { key = "label" })
    end
    layout(s)
    draw(s)
    api.nvim_win_set_cursor(s.win, { 1, 0 })
end

local function delete_selected(s)
    local index = selected(s)
    local item = s.matches[index]
    if not item then return end
    local ok, err = pcall(api.nvim_win_call, s.origin, function()
        api.nvim_buf_delete(item.bufnr, { force = false })
    end)
    if not ok then
        vim.notify(tostring(err), vim.log.levels.WARN)
        return
    end
    refresh(s)
    api.nvim_win_set_cursor(s.win, { math.max(1, math.min(index, #s.matches)), 0 })
end

function M.open(query)
    if active then close(active) end
    local s = {
        origin = api.nvim_get_current_win(), current = api.nvim_get_current_buf(),
        items = {}, matches = {}, id_width = 2,
    }
    collect_buffers(s)
    s.matches = s.items
    s.buf = api.nvim_create_buf(false, true)
    s.prompt = api.nvim_create_buf(false, true)
    for _, buf in ipairs({ s.buf, s.prompt }) do
        vim.bo[buf].bufhidden = "wipe"
        vim.bo[buf].swapfile = false
        vim.b[buf].completion = false
        vim.bo[buf].filetype = "bufferpicker"
    end
    local cfg = picker_config(#s.items)
    cfg.style = "minimal"
    s.win = api.nvim_open_win(s.buf, true, cfg)
    s.prompt_win = api.nvim_open_win(s.prompt, false, {
        relative = "editor", style = "minimal", row = cfg.row, col = cfg.col,
        width = cfg.width, height = 1, border = "rounded",
        title = " Buffers ", title_pos = "left",
    })
    active = s
    for _, win in ipairs({ s.win, s.prompt_win }) do
        vim.wo[win].winhighlight = "Normal:Normal,NormalNC:Normal,FloatBorder:Normal,FloatTitle:Normal,Search:,CurSearch:,IncSearch:"
        vim.wo[win].winblend = 0
        vim.wo[win].wrap = false
        vim.wo[win].scrolloff = 0
        vim.wo[win].sidescrolloff = 0
    end
    vim.wo[s.win].cursorline = true
    vim.wo[s.win].winhighlight = vim.wo[s.win].winhighlight .. ",CursorLine:PmenuSel"
    local function move(delta)
        if #s.matches == 0 then return end
        api.nvim_win_set_cursor(s.win, {
            math.max(1, math.min(#s.matches, selected(s) + delta)), 0,
        })
    end
    local function search()
        api.nvim_set_current_win(s.prompt_win)
        local query = api.nvim_buf_get_lines(s.prompt, 0, 1, false)[1] or ""
        api.nvim_win_set_cursor(s.prompt_win, { 1, #query })
        vim.cmd.startinsert({ bang = true })
    end
    for _, buf in ipairs({ s.buf, s.prompt }) do
        local function map(key, fn, mode)
            vim.keymap.set(mode or { "n", "i" }, key, fn, { buffer = buf, silent = true })
        end
        map("<Esc>", function() close(s) end)
        map("q", function() close(s) end, "n")
        if buf == s.buf then map("dd", function() delete_selected(s) end, "n") end
        map("<Tab>", "<Esc>", "i")
        for _, key in ipairs({ "/", "i" }) do
            map(key, function() search() end, "n")
        end
        map("<C-c>", function() close(s) end)
        map("<CR>", function() accept(s) end)
        map("l", function() accept(s) end, "n")
        for _, key in ipairs({ "<Down>", "<C-n>" }) do map(key, function() move(1) end) end
        for _, key in ipairs({ "<Up>", "<C-p>" }) do map(key, function() move(-1) end) end
        map("<ScrollWheelDown>", function() move(1) end)
        map("<ScrollWheelUp>", function() move(-1) end)
        map("<LeftMouse>", function()
            local mouse = vim.fn.getmousepos()
            if mouse.winid == s.win and mouse.line >= 1 then
                local index = mouse.line
                if index <= #s.matches then accept(s, index) end
            elseif mouse.winid == s.prompt_win then
                api.nvim_win_set_cursor(s.prompt_win, { 1, math.min(
                    math.max(0, mouse.column - 1), #api.nvim_get_current_line()) })
            end
        end)
    end
    s.group = api.nvim_create_augroup("PersonalBuffers", { clear = true })
    local function queue_refresh(rebuild)
        s.rebuild_pending = s.rebuild_pending or rebuild
        if s.refresh_pending then return end
        s.refresh_pending = true
        vim.schedule(function()
            local rebuild_list = s.rebuild_pending
            s.rebuild_pending = false
            s.refresh_pending = false
            if s.closed or not api.nvim_win_is_valid(s.win) or not api.nvim_win_is_valid(s.prompt_win) then return end
            local row = selected(s)
            if rebuild_list then
                local item = s.matches[row]
                collect_buffers(s)
                refresh(s)
                for i, match in ipairs(s.matches) do
                    if item and match.bufnr == item.bufnr then row = i; break end
                end
            else
                draw(s)
            end
            api.nvim_win_set_cursor(s.win, { math.max(1, math.min(row, #s.matches)), 0 })
        end)
    end
    local function buffers_changed() queue_refresh(true) end
    api.nvim_create_autocmd({ "BufAdd", "BufDelete", "BufFilePost" }, {
        group = s.group, callback = buffers_changed,
    })
    local legacy_modified = vim.fn.exists("##BufModifiedSet") == 1
    api.nvim_create_autocmd(legacy_modified and "BufModifiedSet" or "OptionSet", {
        pattern = legacy_modified and "*" or "modified",
        group = s.group, callback = function(args)
            if vim.bo[args.buf].buflisted then queue_refresh(false) end
        end,
    })
    api.nvim_create_autocmd("OptionSet", { group = s.group, pattern = "buflisted", callback = buffers_changed })
    api.nvim_create_autocmd("InsertLeave", {
        group = s.group, buffer = s.prompt, callback = function()
            if not s.closed then api.nvim_set_current_win(s.win) end
        end,
    })
    api.nvim_create_autocmd({ "TextChangedI", "TextChanged", "TextChangedP" }, {
        group = s.group, buffer = s.prompt, callback = function() refresh(s) end,
    })
    api.nvim_create_autocmd("VimResized", { group = s.group, callback = function()
        layout(s)
        draw(s)
    end })
    api.nvim_create_autocmd({ "WinLeave", "WinClosed", "BufWipeout" }, {
        group = s.group, callback = function()
            vim.schedule(function()
                if s.closed then return end
                local win = api.nvim_get_current_win()
                if not api.nvim_win_is_valid(s.win) or not api.nvim_win_is_valid(s.prompt_win)
                    or (win ~= s.win and win ~= s.prompt_win) then close(s) end
            end)
        end,
    })
    if query and query ~= "" then
        api.nvim_buf_set_lines(s.prompt, 0, -1, false, { query })
        refresh(s)
    end
    layout(s)
    draw(s)
    for index, item in ipairs(s.matches) do
        if item.bufnr == s.current then
            api.nvim_win_set_cursor(s.win, { index, 0 })
            break
        end
    end
    vim.cmd.stopinsert()
end


function M.setup()
    api.nvim_create_user_command("Oldfiles", "browse oldfiles", { desc = "Browse recent files" })
    api.nvim_create_user_command("Buffers", function(args) M.open(args.args) end, {
        nargs = "*", desc = "Choose buffers",
    })
    vim.keymap.set("n", "<leader>o", "<Cmd>Buffers<CR>", { desc = "Choose buffer" })
end

return M
