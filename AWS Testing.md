## AWS Testing
### Configure AWS Client
```bash
% apt install awscli
```
```bash
% aws configure
AWS Access Key ID [None]: <REMOVED_AWS_ACCESS_KEY_ID>
AWS Secret Access Key [None]: <REMOVED_AWS_SECRET_ACCESS_KEY>
Default region name [None]: us-east-2
Default output format [None]: JSON
```
```bash
% aws s3 ls
2026-03-24 23:27:52 ssd-s3-hybrid-storage-architecture
```
```bash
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
```bash
% go version
% go version go1.24.0 linux/amd64
```
### Compile main.go
```bash
% go build -o myfs main.go
% ls -l myfs
```
### Prepare mountpoint
```bash
% mkdir -p mnt
% mkdir -p cache_data
```
### Mount
```bash
./myfs \
  -bucket ssd-s3-hybrid-storage-architecture \
  -mountpoint /tmp/myfs \
  -cache /tmp/s3_cache \
  -blocksize 4096 \
  -cache-capacity-mb 64
```

### Switch to another terminal


---

```bash
python3
Python 3.10.12 (main, Mar  3 2026, 11:56:32) [GCC 11.4.0] on linux
Type "help", "copyright", "credits" or "license" for more information.
>>> f = open("/tmp/myfs/test.txt", "wb")
>>> f.write(b"hello async write")
17
```

checking in the third terminal

```bash
>>> f.close()
```



### Third Terminal

---

Check S3

```bash
aws s3 ls s3://ssd-s3-hybrid-storage-architecture/test.txt/0
```

```bash
// check content of remote file
aws s3 cp s3://ssd-s3-hybrid-storage-architecture/test.txt/0 -
```

```bash
// delete remote file
aws s3 rm s3://ssd-s3-hybrid-storage-architecture/test.txt/0
```

Check SSD

```bash
cat /tmp/s3_cache/*meta.json
```

```bash
ls /tmp/myfs
```

Unmount
```bash
fusermount3 -u /tmp/myfs
```

signin.aws.amazon.com
RootUserEmail: <USER_EMAIL>
PWD: <PWD>