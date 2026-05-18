## 1. 启动 MinIO

```bash
./minio server ./test_data --address ":9000" --console-address ":9001"
```

启动后访问：

- API: http://127.0.0.1:9000
- WebUI: http://127.0.0.1:9001
- username/password: 'minioadmin/minioadmin'

## 2. 配置 mc（MinIO 客户端）

```bash
./mc alias set myminio http://127.0.0.1:9000 minioadmin minioadmin
```

## 3. 创建 bucket 并上传测试数据

```bash
./mc mb myminio/test-bucket
echo "hello world" > test.txt
./mc cp test.txt myminio/test-bucket/a/b/0
```

## 4. 编译程序

```bash
go build -o myfs main.go
```

## 5. 创建挂载目录和缓存目录

```bash
mkdir -p ./mnt
mkdir -p ./cache
```

## 6. set MinIO

```bash
export <REMOVED_AWS_ACCESS_KEY_ID>=<YOUR_<REMOVED_AWS_ACCESS_KEY_ID>>
export <REMOVED_AWS_SECRET_ACCESS_KEY>=<YOUR_<REMOVED_AWS_SECRET_ACCESS_KEY>>
export AWS_DEFAULT_REGION=<YOUR_AWS_REGION_NAME>
```

## 7. Start the fs

```bash
./myfs \
  -bucket test-bucket \
  -mountpoint ./mnt \
  -cache ./cache \
  -cache-capacity-mb 1 \
  -endpoint http://127.0.0.1:9000
```

## 8. 验证挂载

```bash
ls ./mnt
ls ./mnt/a
cat ./mnt/a/b
```

expected：

```text
a
b
hello world
```

---

## AWS Testing

### Configure AWS Client

```
% apt install awscli
```

```
% aws configure
AWS Access Key ID [None]: *************JI7Z
AWS Secret Access Key [None]: ************g3zJ
Default region name [None]: us-east-2
Default output format [None]:
```

```
% aws s3 ls
2026-03-24 23:27:52 ssd-s3-hybrid-storage-architecture
```

```
% aws s3 ls s3://ssd-s3-hybrid-storage-architecture --recursive
2026-04-16 14:15:56      12288 demo/test.bin
2026-03-24 23:55:45          0 dir1/
2026-03-24 23:57:40          0 dir1/sub1/
2026-03-24 23:58:51          6 dir1/sub1/test3.md
2026-03-24 23:57:22          9 dir1/test2.md
2026-03-25 01:11:45          6 dir1/test4.md
2026-03-24 23:55:31         34 test1.md
```

### Check go version

```
% go version
% go version go1.24.0 linux/amd64
```

### Compile main.go

```
% go build -o myfs main.go
% ls -l myfs
```

### Prepare mountpoint

```
% mkdir -p mnt
% mkdir -p cache_data
```

### Mount

```
 ./myfs -bucket ssd-s3-hybrid-storage-architecture -mountpoint ./mnt
```

### Switch to another terminal

---

# 新增功能说明（LRU Cache + Eviction）

本项目在缓存层新增以下功能：

## 1. Cache Storage Management

- 支持设置缓存上限(MB)- DefaultMaxCacheBytes

```bash
-cache-capacity-mb <size>
```

---

## 2. LRU（Least Recently Used）策略

- 每个 block 按访问顺序维护
- 最近访问 → 放在前面
- 最久未使用 → 优先淘汰

---

## 3. 自动淘汰（Eviction）

当缓存超过容量时：

### 优先策略

1. 优先淘汰 **clean block**
2. 若必须淘汰 dirty block：
   - 先 flush 到 S3/MinIO
   - 再删除本地缓存

---

## 4. 写回机制（Write-back）

- 写操作先写入 SSD cache
- 标记为 dirty
- 在 flush 或 eviction 时写回 S3

---

# 功能验证

## 1. 写入测试

```bash
echo "new content" > ./mnt/a/b
cat ./mnt/a/b
```

---

## 2. 验证写回

```bash
./mc cat myminio/test-bucket/a/b/0
```

---

## 3. 触发 LRU Eviction

设置小缓存（1MB）后：

```bash
dd if=/dev/zero of=./mnt/bigfile bs=256K count=8
```

作用：

- 写入 2MB 数据
- 超过缓存限制
- 触发 eviction

---

# 测试（单元测试）

```bash
go test ./cache -v
go test ./... -v
```

重点测试：

- cache hit/miss
- dirty block
- flush
- LRU eviction
- clean vs dirty eviction 策略

---

# Functionalities：

- FUSE 文件系统接口
- MinIO/S3 后端存储
- SSD 本地缓存
- LRU 缓存替换策略
- 自动容量管理与淘汰
- Dirty block 写回机制
