# Built by "go run ./tools/release rpm", which passes the version and a tree
# with the checked files. The program must keep the hash from the provenance,
# so nothing here may strip or change it.
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%global _buildhost reproducible
%global use_source_date_epoch_as_buildtime 1
%global clamp_mtime_to_source_date_epoch 1
%global source_date_epoch_from_changelog 0

Name:           nuntius
Version:        %{nuntius_version}
Release:        %{nuntius_revision}
Summary:        Network inspection, comparison and diagnosis
# The source repository does not contain a license file yet.
License:        LicenseRef-Not-Specified
URL:            https://github.com/stickleetoto/Nuntius
Packager:       Nuntius contributors <177337355+stickleetoto@users.noreply.github.com>
AutoReqProv:    no
Requires(pre):  shadow-utils
Recommends:     iproute
Recommends:     iputils

%description
Nuntius shows the network state of a device, stores and compares snapshots,
diagnoses a target layer by layer and offers the same data to local MCP
clients. It contains systemd units for the optional device agent and hub.
Installing the package starts neither of them.

%install
mkdir -p %{buildroot}
cp -a %{nuntius_tree}/. %{buildroot}/

%pre
getent passwd nuntius > /dev/null || useradd --system --user-group --home-dir /var/lib/nuntius --no-create-home --shell /usr/sbin/nologin nuntius

%post
install -d -m 0700 -o nuntius -g nuntius /var/lib/nuntius
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || :
fi

%preun
if [ "$1" = 0 ] && [ -d /run/systemd/system ]; then
	systemctl disable --now nuntius-agent.service nuntius-hub.service || :
fi

# State in /var/lib/nuntius belongs to the user and stays.
%postun
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || :
	if [ "$1" -ge 1 ]; then
		# This restarts only services that already run.
		systemctl try-restart nuntius-agent.service nuntius-hub.service || :
	fi
fi

%files
%attr(0755,root,root) /usr/bin/nuntius
%attr(0644,root,root) /usr/lib/systemd/system/nuntius-agent.service
%attr(0644,root,root) /usr/lib/systemd/system/nuntius-hub.service
%dir %attr(0755,root,root) /usr/share/doc/nuntius
%attr(0644,root,root) %doc /usr/share/doc/nuntius/README.md
%attr(0644,root,root) %doc /usr/share/doc/nuntius/changelog.gz
%attr(0644,root,root) /usr/share/man/man1/nuntius.1.gz
%dir %attr(0755,root,root) /etc/nuntius
%config(noreplace) %attr(0644,root,root) /etc/nuntius/nuntius.env
