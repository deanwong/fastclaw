#!/usr/bin/env python3

from git_filter_repo import FilteringOptions, RepoFilter

# email -> (name, email)
MAPPING = {
    b"wangding85@gmail.com": (
        b"020047",
        b"wangding@htsc.com",
    ),
    b"hoodee86@gmail.com": (
        b"011114",
        b"caoxiao@htsc.com",
    ),
    b"caoxiao@outlook.com": (
        b"011114",
        b"caoxiao@htsc.com",
    ),
    b"Emily53469@users.noreply.github.com": (
        b"025287",
        b"liushanshan@htsc.com",
    ),
    b"zhangxi9202@126.com": (
        b"015320",
        b"zhangxi@htsc.com",
    ),
}

DEFAULT_NAME = b"020047"
DEFAULT_EMAIL = b"wangding@htsc.com"


def commit_callback(commit, metadata):
    #
    # 修改 Author
    #
    author_name, author_email = MAPPING.get(
        commit.author_email,
        (DEFAULT_NAME, DEFAULT_EMAIL),
    )

    commit.author_name = author_name
    commit.author_email = author_email

    #
    # 修改 Committer
    #
    committer_name, committer_email = MAPPING.get(
        commit.committer_email,
        (DEFAULT_NAME, DEFAULT_EMAIL),
    )

    commit.committer_name = committer_name
    commit.committer_email = committer_email

    #
    # 修改 Message
    #
    prefix = b"#LLMPF-"

    if not commit.message.startswith(prefix):
        commit.message = prefix + b"4491# " + commit.message


filter = RepoFilter(
    FilteringOptions.default_options(),
    commit_callback=commit_callback,
)

filter.run()