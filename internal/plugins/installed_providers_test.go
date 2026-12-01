package plugins

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/llm"
	"assistente/internal/pluginpackage"
	"assistente/internal/providers"

	"gorm.io/gorm"
)

func TestReplacementRequiresCompatibleConsumers(t *testing.T) {
	const key = "providers/equipe"
	source := providerSourceBinding{PluginProviderBinding: database.PluginProviderBinding{InstallationID: "origem", ComponentKey: key, Digest: "antigo"}, CurrentDigest: "novo", AcceptedDefinition: "a"}
	consumer := providerSourceBinding{PluginProviderBinding: database.PluginProviderBinding{InstallationID: "outro", ComponentKey: key, Digest: "pacote"}, CurrentDigest: "pacote", AcceptedDefinition: "b"}
	consumer.ConsumerOnly = true
	for _, tc := range []struct {
		name string
		edit func(*providerSourceBinding)
		want error
	}{
		{"compatível", func(*providerSourceBinding) {}, nil},
		{"requisito diferente", func(b *providerSourceBinding) { b.AcceptedDefinition = "a" }, ErrProviderSourceIncompatible},
		{"sem requisito conhecido", func(b *providerSourceBinding) { b.AcceptedDefinition = "" }, ErrProviderSourceIncompatible},
		{"revisão trocada", func(b *providerSourceBinding) { b.CurrentDigest = "posterior" }, ErrProviderSourceIncompatible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := consumer
			tc.edit(&b)
			_, err := replacementSource([]providerSourceBinding{source, b}, source.InstallationID, key, source.CurrentDigest, "b")
			if !errors.Is(err, tc.want) {
				t.Fatalf("esperava %v, recebeu %v", tc.want, err)
			}
		})
	}
}

func TestRegisterProviderFromReviewedPackage(t *testing.T) {
	db := managedJobTestDB(t)

	source := database.WithUserID(t.Context(), "author")
	target := database.WithUserID(t.Context(), "recipient")
	repo := database.NewProviderRepository(db)
	original := database.LLMProvider{ID: "author-private-id", Name: "Equipe", BaseURL: "https://example.test/v1", Type: "openai", CredentialPattern: "author-private-credential"}
	if err := repo.SaveLLMProvider(source, &original); err != nil {
		t.Fatal(err)
	}
	var synced []string
	unavailable := errors.New("registro indisponível")
	refreshErr := unavailable
	inventory := NewInventory(db).WithProviderConsumers(func(use func(map[string][]string, bool) error) error { return use(map[string][]string{}, true) }).WithProviderRemoval(func(commit func() ([]string, error)) error { _, err := commit(); return err }).WithProviderRefresh(func(_ context.Context, id string, _ commandsecurity.Admission) error {
		synced = append(synced, id)
		return refreshErr
	})
	_, snapshot, err := inventory.BuildPackage(source, BuilderRequest{Name: "equipe", Providers: []string{original.Slug}})
	if err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, fn func() error) error { return fn() }
	install := func(ctx context.Context) string {
		t.Helper()
		item, err := inventory.InstallSource(ctx, "equipe", snapshot.Digest, "", nil, allow, func() (*pluginpackage.LocalSnapshot, error) { return snapshot, nil })
		if err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	id := install(target)
	withoutConsumers := inventory.WithProviderConsumers(func(func(map[string][]string, bool) error) error {
		t.Fatal("leitura dos perfis sem provedor vinculado")
		return nil
	})
	if preview, err := withoutConsumers.ProviderRemovalPreview(target, id, snapshot.Digest); err != nil || len(preview) != 0 {
		t.Fatal(preview, err)
	}
	key := "providers/" + original.Slug
	sourceInstallation := install(source)
	checkReason := func(ctx context.Context, installation, want string) {
		t.Helper()
		preview := DiscoverComponents(snapshot)
		if err := inventory.DescribeExistingProviders(ctx, preview, snapshot, ""); err != nil {
			t.Fatal(err)
		}
		details, err := inventory.InstalledComponents(ctx, installation, snapshot.Digest)
		if err != nil {
			t.Fatal(err)
		}
		for _, list := range [][]Component{preview, details} {
			if len(list) != 1 || list[0].Reason != want || list[0].Active {
				t.Fatalf("esperado %q, recebeu %+v", want, list)
			}
		}
	}
	t.Run("atualização de um provedor reutilizado", func(t *testing.T) {
		for _, scenario := range []string{"equivalente", "pacote alterado", "cadastro alterado", "ambos alterados igualmente", "componente retirado"} {
			t.Run(scenario, func(t *testing.T) {
				account := database.WithUserID(t.Context(), scenario)
				registered := original
				registered.UserID = ""
				registered.ID = "local-" + scenario
				registered.CredentialPattern = "local-private"
				if err := repo.SaveLLMProvider(account, &registered); err != nil {
					t.Fatal(err)
				}
				installation := install(account)
				items, err := inventory.InstalledComponents(account, installation, snapshot.Digest)
				if err != nil {
					t.Fatal(err)
				}
				if err := inventory.ReuseProvider(account, installation, snapshot.Digest, key, items[0].ProviderRevision, allow); err != nil {
					t.Fatal(err)
				}

				request := BuilderRequest{Name: "equipe", Version: "2", Providers: []string{original.Slug}}
				if scenario == "componente retirado" {
					other := database.LLMProvider{ID: "outro", Name: "Outro", Type: "openai", BaseURL: "https://outro.example/v1"}
					if err := repo.SaveLLMProvider(source, &other); err != nil {
						t.Fatal(err)
					}
					request.Providers = []string{other.Slug}
				}
				if scenario == "pacote alterado" || scenario == "ambos alterados igualmente" {
					changed := original
					changed.Timeout++
					if err := repo.SaveLLMProvider(source, &changed); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := repo.SaveLLMProvider(source, &original); err != nil {
							t.Error(err)
						}
					})
				}
				_, candidate, err := inventory.BuildPackage(source, request)
				if err != nil {
					t.Fatal(err)
				}
				review, err := inventory.PreviewUpdateBindings(account, installation, snapshot.Digest)
				if err != nil {
					t.Fatal(err)
				}
				update := func() error {
					_, err := inventory.InstallSource(account, candidate.Origin, candidate.Digest, snapshot.Digest, &review, allow, func() (*pluginpackage.LocalSnapshot, error) { return candidate, nil })
					return err
				}
				if scenario == "cadastro alterado" || scenario == "ambos alterados igualmente" {
					registered.Timeout++
					if err := repo.SaveLLMProvider(account, &registered); err != nil {
						t.Fatal(err)
					}
					if err := update(); !errors.Is(err, ErrInstallationChanged) {
						t.Fatalf("prévia antes da edição: %v", err)
					}
					review, err = inventory.PreviewUpdateBindings(account, installation, snapshot.Digest)
					if err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "equivalente" {
					var rev database.PluginRevision
					if err := db.Where("installation_id=? AND digest=?", installation, snapshot.Digest).First(&rev).Error; err != nil {
						t.Fatal(err)
					}
					priorIndex := slices.Clone(rev.ProviderRequirements)
					if err := db.Model(&rev).UpdateColumn("provider_requirements", nil).Error; err != nil {
						t.Fatal(err)
					}
					projected := DiscoverComponents(candidate)
					review, err = inventory.PreviewProviderDependencies(account, installation, snapshot.Digest, candidate, projected)
					if err != nil || projected[0].Reason != "providerAlreadyAvailable" {
						t.Fatal(projected, err)
					}
					if err := db.Model(&rev).UpdateColumn("provider_requirements", priorIndex).Error; err != nil {
						t.Fatal(err)
					}
					if err := update(); !errors.Is(err, ErrInstallationChanged) {
						t.Fatalf("índice materializado após prévia: %v", err)
					}
					projected = DiscoverComponents(candidate)
					review, err = inventory.PreviewProviderDependencies(account, installation, snapshot.Digest, candidate, projected)
					if err != nil || projected[0].Reason != "providerInUse" {
						t.Fatal(projected, err)
					}
				}
				if err := update(); err != nil {
					t.Fatal(err)
				}
				var links []database.PluginProviderBinding
				if err := db.Where("installation_id=?", installation).Find(&links).Error; err != nil {
					t.Fatal(err)
				}
				if scenario == "equivalente" {
					if len(links) != 1 || !links[0].ConsumerOnly || links[0].Digest != candidate.Digest || links[0].ProviderID != registered.ID {
						t.Fatal(links)
					}
					items, err := inventory.InstalledComponents(account, installation, candidate.Digest)
					if err != nil || len(items) != 1 || items[0].Reason != "providerInUse" {
						t.Fatal(items, err)
					}
				} else if len(links) != 0 {
					t.Fatal(links)
				}
				kept, err := repo.GetBySlug(account, original.Slug)
				if err != nil || kept.ID != registered.ID || kept.CredentialPattern != "local-private" || kept.Timeout != registered.Timeout {
					t.Fatal(kept, err)
				}
			})
		}
	})
	checkReason(source, sourceInstallation, "providerAlreadyAvailable")
	checkReason(target, id, "")
	if err := inventory.RegisterProvider(source, sourceInstallation, snapshot.Digest, key, allow); !errors.Is(err, ErrProviderSlugTaken) {
		t.Fatalf("provedor preexistente: %v", err)
	}
	homonymAccount := database.WithUserID(t.Context(), "recipient-with-provider")
	homonym := database.LLMProvider{ID: "other-local-id", Name: original.Name, BaseURL: "https://local.test/v1", Type: "openai", CredentialPattern: "local-secret-reference"}
	if err := repo.SaveLLMProvider(homonymAccount, &homonym); err != nil {
		t.Fatal(err)
	}
	homonymInstallation := install(homonymAccount)
	checkReason(homonymAccount, homonymInstallation, "providerSlugTaken")
	if err := inventory.RegisterProvider(homonymAccount, homonymInstallation, snapshot.Digest, key, allow); !errors.Is(err, ErrProviderSlugTaken) {
		t.Fatalf("colisão no destino: %v", err)
	}
	preserved, err := repo.GetBySlug(homonymAccount, original.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if preserved.ID != homonym.ID || preserved.BaseURL != homonym.BaseURL || preserved.CredentialPattern != homonym.CredentialPattern || len(synced) != 0 {
		t.Fatal("o cadastro com colisão alterou ou sincronizou o provedor local")
	}
	if err := inventory.RegisterProvider(target, id, snapshot.Digest, key, func(_ *gorm.DB, _ func() error) error { return unavailable }); !errors.Is(err, unavailable) {
		t.Fatalf("admissão recusada: %v", err)
	}
	if _, err := repo.GetBySlug(target, original.Slug); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("publicação sem admissão: %v", err)
	}
	if err := inventory.RegisterProvider(target, id, snapshot.Digest, key, allow); !errors.Is(err, ErrProviderSyncPending) {
		t.Fatal(err)
	}
	local, err := repo.GetBySlug(target, original.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if local.ID == original.ID || local.CredentialPattern == original.CredentialPattern || local.IsDefault || !local.RequiresExplicitDefault {
		t.Fatalf("cadastro herdou o estado da origem")
	}
	refreshErr = nil
	t.Run("prévia compara as três definições do vínculo", func(t *testing.T) {
		edited := original
		edited.Name = "Equipe revisada"
		if err := repo.SaveLLMProvider(source, &edited); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := repo.SaveLLMProvider(source, &original); err != nil {
				t.Error(err)
			}
		})
		_, candidate, err := inventory.BuildPackage(source, BuilderRequest{Name: "equipe", Providers: []string{original.Slug}})
		if err != nil {
			t.Fatal(err)
		}
		check := func(want string) {
			t.Helper()
			items := DiscoverComponents(candidate)
			if err := inventory.DescribeExistingProviders(target, items, candidate, id); err != nil {
				t.Fatal(err)
			}
			if len(items) != 1 || items[0].Reason != want || !slices.Equal(items[0].ProviderChangedFields, []string{"name"}) {
				t.Fatalf("esperava %s, obteve %+v", want, items)
			}
		}
		check("providerPackageChanged")
		t.Cleanup(func() {
			if err := repo.SaveLLMProvider(target, local); err != nil {
				t.Error(err)
			}
		})
		changed := *local
		changed.Name = "Equipe pessoal"
		if err := repo.SaveLLMProvider(target, &changed); err != nil {
			t.Fatal(err)
		}
		check("providerBothChanged")
		for _, c := range []database.Conversation{
			{UserID: "recipient", Title: "Com vínculo", PluginAgentGeneration: "ativação anterior", PluginAgentProvider: local.ID, PluginAgentModel: "modelo"},
			{UserID: "recipient", Title: "Somente histórico"},
			{UserID: "outra-conta", Title: "Privada", PluginAgentGeneration: "outra", PluginAgentProvider: local.ID, PluginAgentModel: "modelo"},
			{UserID: "recipient", Title: "Provedor homônimo", PluginAgentGeneration: "outra", PluginAgentProvider: local.Slug, PluginAgentModel: "modelo"},
		} {
			if err := db.Create(&c).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Delete(&c).Error; err != nil {
					t.Error(err)
				}
			})
		}
		plan, err := inspectProviderReplacement(target, db, id, snapshot.Digest, key)
		if err != nil || plan.local.ID != local.ID || !slices.Equal(plan.fields, []string{"name"}) || len(plan.inherited) != 1 || plan.inherited[0].Title != "Com vínculo" || plan.inherited[0].Model != "modelo" {
			t.Fatalf("origem e alteração revisáveis: %+v %v", plan, err)
		}
		changed.BaseURL = "https://outro.example/v1"
		if err := repo.SaveLLMProvider(target, &changed); err != nil {
			t.Fatal(err)
		}
		projected := DiscoverComponents(snapshot)
		if err := inventory.DescribeExistingProviders(target, projected, snapshot, id); err != nil || projected[0].Reason != "providerInheritedModelEndpoint" {
			t.Fatal(projected, err)
		}
		if _, err := inventory.PreviewProviderReplacement(target, id, snapshot.Digest, key); !errors.Is(err, providers.ErrInheritedModelEndpoint) {
			t.Fatalf("troca de endereço com modelo herdado: %v", err)
		}
		removal, err := inventory.ProviderRemovalPreview(target, id, snapshot.Digest)
		if err != nil || !removal[original.Slug].Preserve || !slices.Contains(removal[original.Slug].InheritedConversations, "Com vínculo (modelo)") {
			t.Fatal(removal, err)
		}
		changed.BaseURL = local.BaseURL
		if err := repo.SaveLLMProvider(target, &changed); err != nil {
			t.Fatal(err)
		}
		// Uma revisão antiga pode preceder o índice de definições de provedores.
		var accepted database.PluginRevision
		if err := db.Select("provider_requirements").Where("installation_id=? AND digest=?", id, snapshot.Digest).Take(&accepted).Error; err != nil {
			t.Fatal(err)
		}
		updateIndex := func(index []byte) error {
			return db.Model(&database.PluginRevision{}).Where("installation_id=? AND digest=?", id, snapshot.Digest).UpdateColumn("provider_requirements", index).Error
		}
		t.Cleanup(func() {
			if err := updateIndex(accepted.ProviderRequirements); err != nil {
				t.Error(err)
			}
		})
		if err := updateIndex(nil); err != nil {
			t.Fatal(err)
		}
		check("providerDefinitionChanged")
		if _, err := inspectProviderReplacement(target, db, id, snapshot.Digest, key); !errors.Is(err, ErrComponentUnavailable) {
			t.Fatalf("substituição sem a definição aceita: %v", err)
		}
	})
	t.Run("segundo plugin compartilha sem tomar posse", func(t *testing.T) {
		_, second, err := inventory.BuildPackage(source, BuilderRequest{Name: "segundo", Providers: []string{original.Slug}})
		if err != nil {
			t.Fatal(err)
		}
		install2, err := inventory.InstallSource(target, "segundo", second.Digest, "", nil, allow, func() (*pluginpackage.LocalSnapshot, error) { return second, nil })
		if err != nil {
			t.Fatal(err)
		}
		before, err := inventory.ProviderRemovalPreview(target, id, snapshot.Digest)
		if err != nil {
			t.Fatal(err)
		}
		items, err := inventory.InstalledComponents(target, install2.ID, second.Digest)
		if err != nil || len(items) != 1 || items[0].ProviderRevision == "" {
			t.Fatal(items, err)
		}
		if err = inventory.ReuseProvider(target, install2.ID, second.Digest, key, "obsoleta", allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		for range 2 {
			if err = inventory.ReuseProvider(target, install2.ID, second.Digest, key, items[0].ProviderRevision, allow); err != nil {
				t.Fatal(err)
			}
		}
		oldBindings, err := inventory.PreviewUpdateBindings(target, id, snapshot.Digest)
		if err != nil {
			t.Fatal(err)
		}
		_, update, err := inventory.BuildPackage(source, BuilderRequest{Name: "equipe", Version: "2", Providers: []string{original.Slug}})
		if err != nil {
			t.Fatal(err)
		}
		oldRemoval, err := inventory.ProviderRemovalPreview(target, install2.ID, second.Digest)
		if err != nil {
			t.Fatal(err)
		}
		reviewSource, err := inventory.PreviewProviderSource(target, install2.ID, second.Digest, key)
		if err != nil || reviewSource.From != "equipe (equipe)" || reviewSource.To != "segundo (segundo)" || !slices.Equal(reviewSource.Consumers, []string{"equipe (equipe)", "segundo (segundo)"}) {
			t.Fatal(reviewSource, err)
		}
		t.Run("troca de fonte com perfil e conversas homônimas", func(t *testing.T) {
			withProfile := inventory.WithProviderConsumers(func(use func(map[string][]string, bool) error) error {
				return use(map[string][]string{local.ID: {"equipe"}}, true)
			})
			newSession := func() database.ACPSession {
				t.Helper()
				c := database.Conversation{UserID: "recipient", Title: "equipe"}
				if err := db.Create(&c).Error; err != nil {
					t.Fatal(err)
				}
				s := database.ACPSession{UserID: c.UserID, ConversationID: c.ID, ProviderID: local.ID, SessionID: "agent-private"}
				if err := db.Create(&s).Error; err != nil {
					t.Fatal(err)
				}
				return s
			}
			session := newSession()
			prior, err := withProfile.PreviewProviderSource(target, install2.ID, second.Digest, key)
			if err != nil || !slices.Contains(prior.Consumers, "equipe") || !slices.Equal(prior.ACPConversations, []string{"equipe"}) {
				t.Fatal(prior, err)
			}
			if err := db.Delete(&session).Error; err != nil {
				t.Fatal(err)
			}
			replacement := newSession()
			defer func() {
				if err := db.Delete(&replacement).Error; err != nil {
					t.Error(err)
				}
			}()
			if err := withProfile.TransferProviderSource(target, install2.ID, second.Digest, key, prior.Token, allow); !errors.Is(err, ErrInstallationChanged) {
				t.Fatalf("troca após substituição por conversa homônima: %v", err)
			}
		})
		withNewProfile := inventory.WithProviderConsumers(func(use func(map[string][]string, bool) error) error {
			return use(map[string][]string{local.ID: {"perfil novo"}}, true)
		})
		if err := withNewProfile.TransferProviderSource(target, install2.ID, second.Digest, key, reviewSource.Token, allow); !errors.Is(err, ErrInstallationChanged) || !strings.Contains(err.Error(), "PLUGIN_PROVIDER_REVIEW_CHANGED") {
			t.Fatalf("prévia obsoleta: %v", err)
		}
		if err := inventory.TransferProviderSource(source, install2.ID, second.Digest, key, reviewSource.Token, allow); err == nil {
			t.Fatal("outra conta transferiu a fonte")
		}
		if err := inventory.TransferProviderSource(target, install2.ID, second.Digest, key, reviewSource.Token, func(*gorm.DB, func() error) error { return unavailable }); !errors.Is(err, unavailable) {
			t.Fatal(err)
		}
		if err := inventory.TransferProviderSource(target, install2.ID, second.Digest, key, reviewSource.Token, allow); err != nil {
			t.Fatal(err)
		}
		if err := inventory.UninstallReviewed(target, install2.ID, second.Digest, "remove", oldRemoval, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatalf("remoção após troca: %v", err)
		}
		if _, err := inventory.InstallSource(target, "equipe", update.Digest, snapshot.Digest, &oldBindings, allow, func() (*pluginpackage.LocalSnapshot, error) { return update, nil }); !errors.Is(err, ErrInstallationChanged) {
			t.Fatalf("atualização após troca: %v", err)
		}
		reverse, err := inventory.PreviewProviderSource(target, id, snapshot.Digest, key)
		if err != nil || reverse.From != reviewSource.To || reverse.To != reviewSource.From {
			t.Fatal(reverse, err)
		}
		if err := inventory.TransferProviderSource(target, id, snapshot.Digest, key, reverse.Token, allow); err != nil {
			t.Fatal(err)
		}
		originalURL := local.BaseURL
		local.BaseURL = "https://changed.test/v1"
		if err := repo.SaveLLMProvider(target, local); err != nil {
			t.Fatal(err)
		}
		for _, binding := range []struct {
			installation string
			revision     *pluginpackage.LocalSnapshot
			owns         bool
		}{{id, snapshot, true}, {install2.ID, second, false}} {
			preview := DiscoverComponents(binding.revision)
			if err := inventory.DescribeExistingProviders(target, preview, binding.revision, binding.installation); err != nil {
				t.Fatal(err)
			}
			items, err := inventory.InstalledComponents(target, binding.installation, binding.revision.Digest)
			if err != nil {
				t.Fatal(err)
			}
			for _, list := range [][]Component{preview, items} {
				if len(list) != 1 || list[0].Reason != "providerLocalChanged" || list[0].Active != binding.owns || list[0].ProviderRevision != "" {
					t.Fatalf("vínculo divergente: %+v", list)
				}
			}
		}
		if _, err := inventory.PreviewProviderSource(target, install2.ID, second.Digest, key); !errors.Is(err, ErrProviderSourceIncompatible) {
			t.Fatalf("definição incompatível: %v", err)
		}
		local.BaseURL = originalURL
		if err := repo.SaveLLMProvider(target, local); err != nil {
			t.Fatal(err)
		}
		after, err := inventory.ProviderRemovalPreview(target, id, snapshot.Digest)
		if err != nil || !after[original.Slug].Preserve || len(after[original.Slug].Consumers) != 1 || after[original.Slug].Consumers[0] != "segundo (segundo)" {
			t.Fatal(after, err)
		}
		if err = inventory.UninstallReviewed(target, id, snapshot.Digest, "remove", before, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		review, err := inventory.ProviderRemovalPreview(target, install2.ID, second.Digest)
		if err != nil || !review[original.Slug].Preserve {
			t.Fatal(review, err)
		}
		if err = inventory.UninstallReviewed(target, install2.ID, second.Digest, "remove", review, allow); err != nil {
			t.Fatal(err)
		}
		remaining, err := repo.GetBySlug(target, original.Slug)
		if err != nil || remaining.ID != local.ID {
			t.Fatal(remaining, err)
		}
	})
	if err := inventory.RegisterProvider(target, id, snapshot.Digest, key, allow); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 2 || synced[0] != local.ID || synced[1] != local.ID {
		t.Fatalf("sincronizações: %v", synced)
	}
	components, err := inventory.InstalledComponents(target, id, snapshot.Digest)
	if err != nil || len(components) != 1 || !components[0].Active || components[0].Slug != original.Slug {
		t.Fatalf("componentes após o cadastro: %+v, %v", components, err)
	}
	if err := repo.DeleteLLMProvider(target, local.ID); err != nil {
		t.Fatal(err)
	}
	if err := inventory.RegisterProvider(target, id, snapshot.Digest, key, allow); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 3 || synced[2] == local.ID {
		t.Fatalf("recadastro após exclusão: %v", synced)
	}
	t.Run("substituição revisada e preservação do modelo herdado", func(t *testing.T) {
		t.Cleanup(database.SetDB(db))
		account := database.WithUserID(t.Context(), "herança")
		id := install(account)
		if err := inventory.RegisterProvider(account, id, snapshot.Digest, key, allow); err != nil {
			t.Fatal(err)
		}
		registry := llm.NewProviderRegistry()
		i := inventory.WithProviderReplacement(providers.NewService(providers.ServiceConfig{Store: providers.NewDBStore(), Registry: registry}))
		row, err := repo.GetBySlug(account, original.Slug)
		if err != nil {
			t.Fatal(err)
		}
		row.BaseURL = "https://local.example/v1"
		if err := repo.SaveLLMProvider(account, row); err != nil {
			t.Fatal(err)
		}
		review, err := i.PreviewProviderReplacement(account, id, snapshot.Digest, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := i.PreviewProviderReplacement(account, id, "digest-obsoleto", key); !errors.Is(err, errProviderReviewChanged) {
			t.Fatalf("revisão vencida: %v", err)
		}
		saveConversation := func() database.Conversation {
			c := database.Conversation{UserID: "herança", Title: "Agente", PluginAgentGeneration: "anterior", PluginAgentProvider: row.ID, PluginAgentModel: "modelo"}
			if err := db.Create(&c).Error; err != nil {
				t.Fatal(err)
			}
			return c
		}
		c := saveConversation()
		if err := i.ReplaceProvider(account, id, snapshot.Digest, key, review.Token, allow); !errors.Is(err, providers.ErrInheritedModelEndpoint) {
			t.Fatal(err)
		}
		before, err := i.ProviderRemovalPreview(account, id, snapshot.Digest)
		if err != nil || !before[row.Slug].Preserve {
			t.Fatal(before, err)
		}
		if err := db.Delete(&c).Error; err != nil {
			t.Fatal(err)
		}
		c = saveConversation()
		if err := i.UninstallReviewed(account, id, snapshot.Digest, "remove", before, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		if err := db.Delete(&c).Error; err != nil {
			t.Fatal(err)
		}
		review, err = i.PreviewProviderReplacement(account, id, snapshot.Digest, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := i.ReplaceProvider(account, id, snapshot.Digest, key, review.Token, allow); err != nil {
			t.Fatal(err)
		}
		if err := i.ReplaceProvider(account, id, snapshot.Digest, key, review.Token, allow); !errors.Is(err, errProviderReviewChanged) {
			t.Fatalf("definição já aplicada: %v", err)
		}
		if got := registry.Get(row.ID); got == nil || got.BaseURL != original.BaseURL || got.CredentialPattern != "example.test" {
			t.Fatal(got)
		}
	})
	t.Run("substituição escolhida na prévia é atômica com a atualização", func(t *testing.T) {
		t.Cleanup(database.SetDB(db))
		account := database.WithUserID(t.Context(), "previa")
		id := install(account)
		if err := inventory.RegisterProvider(account, id, snapshot.Digest, key, allow); err != nil {
			t.Fatal(err)
		}
		registry := llm.NewProviderRegistry()
		i := inventory.WithProviderReplacement(providers.NewService(providers.ServiceConfig{Store: providers.NewDBStore(), Registry: registry}))
		local, err := repo.GetBySlug(account, original.Slug)
		if err != nil {
			t.Fatal(err)
		}
		local.Name = "Nome local"
		local.BaseURL = "https://anterior.example/v1"
		profile := database.PluginProfileActivation{InstallationID: id, Digest: snapshot.Digest, ComponentKey: "profiles/anterior", Slug: "anterior", Definition: []byte(`{"name":"Anterior","chat":{"llm_provider":"` + local.Slug + `","response_timeout":60,"disable_tools":true}}`)}
		if err := db.Create(&profile).Error; err != nil {
			t.Fatal(err)
		}
		if err := repo.SaveLLMProvider(account, local); err != nil {
			t.Fatal(err)
		}
		_, candidate, err := i.BuildPackage(source, BuilderRequest{Name: "equipe", Version: "2", Providers: []string{original.Slug}})
		if err != nil {
			t.Fatal(err)
		}
		components := DiscoverComponents(candidate)
		bindings, err := i.PreviewProviderDependencies(account, id, snapshot.Digest, candidate, components)
		if err != nil {
			t.Fatal(err)
		}
		setDisabled := func(value bool) {
			t.Helper()
			if err := db.Model(&database.PluginInstallation{}).Where("id=?", id).Update("disabled", value).Error; err != nil {
				t.Fatal(err)
			}
		}
		if _, err := i.PreviewProviderReplacement(account, id, snapshot.Digest, key); !errors.Is(err, errReplacementRequirements) {
			t.Fatalf("perfil ainda ativo nos detalhes: %v", err)
		}
		setDisabled(true)
		if options, err := i.PreviewUpdateReplacements(account, id, snapshot.Digest, candidate, components); err != nil || len(options) != 0 {
			t.Fatal(options, err)
		}
		setDisabled(false)
		reviews, err := i.PreviewUpdateReplacements(account, id, snapshot.Digest, candidate, components)
		if err != nil || reviews[key].Token == "" || reviews[key].ProviderID != local.ID {
			t.Fatal(reviews, err)
		}
		update := func(admit commandsecurity.Admission) error {
			_, err := i.InstallSource(account, candidate.Origin, candidate.Digest, snapshot.Digest, &bindings, admit, func() (*pluginpackage.LocalSnapshot, error) { return candidate, nil })
			return err
		}
		bindings.SelectedProviders = map[string]string{key: "token vencido"}
		if err := update(allow); !errors.Is(err, errProviderReviewChanged) {
			t.Fatal(err)
		}
		bindings.SelectedProviders[key] = reviews[key].Token
		denied := errors.New("conta encerrada")
		if err := update(func(*gorm.DB, func() error) error { return denied }); !errors.Is(err, denied) {
			t.Fatal(err)
		}
		if pending, err := repo.GetBySlug(account, original.Slug); err != nil || pending.Name != local.Name || registry.Get(local.ID) != nil {
			t.Fatal(pending, err)
		}
		if err := update(allow); err != nil {
			t.Fatal(err)
		}
		var link database.PluginProviderBinding
		if err := db.Where("installation_id=? AND component_key=?", id, key).Take(&link).Error; err != nil || link.Digest != candidate.Digest {
			t.Fatal(link, err)
		}
		syncInventory := i.WithProviderRefresh(i.providerService.RefreshPackagedProvider)
		other := database.WithUserID(account, "outra-conta")
		for _, ctx := range []context.Context{account, other} {
			if err := syncInventory.SyncSavedProvider(ctx, local.ID, allow); err != nil {
				t.Fatal(err)
			}
		}
		if got := registry.Get(local.ID); got == nil || got.Name != original.Name {
			t.Fatal(got)
		}
		if _, err := i.InstalledComponents(account, id, candidate.Digest); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("sessão ACP salva preserva o provedor", func(t *testing.T) {
		account := database.WithUserID(t.Context(), "saved-session")
		plugin := install(account)
		if err := inventory.RegisterProvider(account, plugin, snapshot.Digest, key, allow); err != nil {
			t.Fatal(err)
		}
		provider, err := repo.GetBySlug(account, original.Slug)
		if err != nil {
			t.Fatal(err)
		}
		preview := func() map[string]ProviderRemovalItem {
			t.Helper()
			items, err := inventory.ProviderRemovalPreview(account, plugin, snapshot.Digest)
			if err != nil {
				t.Fatal(err)
			}
			return items
		}
		save := func(owner, title string) database.ACPSession {
			t.Helper()
			c := database.Conversation{UserID: owner, Title: title}
			if err := db.Create(&c).Error; err != nil {
				t.Fatal(err)
			}
			s := database.ACPSession{UserID: owner, ConversationID: c.ID, ProviderID: provider.ID, SessionID: "agent-private"}
			if err := db.Create(&s).Error; err != nil {
				t.Fatal(err)
			}
			return s
		}
		save("other-account", "outra conta")
		before := preview()
		if before[original.Slug].Preserve {
			t.Fatal("sessão de outra conta preservou o cadastro")
		}
		first := save("saved-session", "Revisão do contrato")
		review := preview()
		item := review[original.Slug]
		if !item.Preserve || !slices.Equal(item.ACPConversations, []string{"Revisão do contrato"}) {
			t.Fatal(item)
		}
		if err := inventory.UninstallReviewed(account, plugin, snapshot.Digest, "remove", before, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatalf("remoção com sessão nova: %v", err)
		}
		if err := db.Delete(&first).Error; err != nil {
			t.Fatal(err)
		}
		if preview()[original.Slug].Preserve {
			t.Fatal("somente o histórico da conversa preservou o provedor")
		}
		save("saved-session", "Revisão do contrato")
		if err := inventory.UninstallReviewed(account, plugin, snapshot.Digest, "remove", review, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatalf("conversa substituída por homônima: %v", err)
		}
		components := DiscoverComponents(snapshot)
		if err := inventory.DescribeExistingProviders(account, components, snapshot, plugin); err != nil || !slices.Equal(components[0].ACPConversations, item.ACPConversations) {
			t.Fatal(components, err)
		}
		if err := inventory.UninstallReviewed(account, plugin, snapshot.Digest, "remove", preview(), allow); err != nil {
			t.Fatal(err)
		}
		kept, err := repo.GetBySlug(account, original.Slug)
		if err != nil || kept.ID != provider.ID {
			t.Fatal(kept, err)
		}
	})
	for _, choice := range []string{"detach", "remove"} {
		t.Run(choice, func(t *testing.T) {
			account := database.WithUserID(t.Context(), choice)
			plugin := install(account)
			if err := inventory.RegisterProvider(account, plugin, snapshot.Digest, key, allow); err != nil {
				t.Fatal(err)
			}
			preview, err := inventory.ProviderRemovalPreview(account, plugin, snapshot.Digest)
			if err != nil || len(preview) != 1 {
				t.Fatal(preview, err)
			}
			local, err := repo.GetBySlug(account, original.Slug)
			if err != nil {
				t.Fatal(err)
			}
			if err := inventory.ChangeInstallation(account, plugin, snapshot.Digest, "uninstall", allow); !errors.Is(err, ErrInstallationChanged) {
				t.Fatalf("sem decisão: %v", err)
			}
			local.Name = "Renomeado"
			if err := repo.SaveLLMProvider(account, local); err != nil {
				t.Fatal(err)
			}
			if err := inventory.UninstallReviewed(account, plugin, snapshot.Digest, choice, preview, allow); !errors.Is(err, ErrInstallationChanged) {
				t.Fatalf("prévia anterior à edição: %v", err)
			}
			preview, err = inventory.ProviderRemovalPreview(account, plugin, snapshot.Digest)
			if err != nil {
				t.Fatal(err)
			}
			if err := inventory.UninstallReviewed(account, plugin, snapshot.Digest, choice, preview, allow); err != nil {
				t.Fatal(err)
			}
			after, err := repo.GetBySlug(account, original.Slug)
			if choice == "detach" && (err != nil || after.ID != local.ID) {
				t.Fatal(after, err)
			}
			if choice == "remove" && !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatal(after, err)
			}
			var count int64
			if err := db.Model(&database.PluginProviderBinding{}).Where("installation_id=?", plugin).Count(&count).Error; err != nil || count != 0 {
				t.Fatal(count, err)
			}
		})
	}
}
